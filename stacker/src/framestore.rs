//! Calibrated f16 CFA frames, held in RAM when they fit the budget. An overflow stack
//! can use a scratch file or retain a subset in RAM and stream the rest from FITS, with
//! on-demand row-window calibration (see `stack::Overflow`). Both disk backings keep
//! a per-frame read-ahead cache.
//!
//! Stacking walks the output in strips, and with many frames a strip is only a few rows tall,
//! while each frame's source window for it is tens of rows. Reading straight from disk strip
//! by strip would re-read each file several times in small pieces. So both disk backings keep,
//! per frame, a block of rows read ahead in one piece (about [`FrameStore::set_read_budget`]
//! bytes across all kept frames) and serve strips from it: each file is read about once, in
//! large sequential pieces.
//!
//! With [`FrameStore::new_fits_direct`], sessions that exceed the RAM budget write no
//! temporary file. Stacking calibrates uncached row windows with a two-row margin so
//! hot/cold pixel replacement is bit-for-bit identical to full-frame calibration.

use std::fs::{File, OpenOptions};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};

use crate::calib::{pack_cfa_f16_into, CalibrationContext};
use crate::error::{Result, StageError};
use crate::fits::{decode_pixels, read_fits_rows_raw};

/// Metadata needed to read a row range directly from an original uncompressed FITS sub.
#[derive(Debug, Clone)]
pub struct FitsFrameSource {
    pub path: PathBuf,
    pub data_offset: u64,
    pub bitpix: i32,
    pub bscale: f64,
    pub bzero: f64,
    pub calib_idx: usize,
}

enum Backing {
    Ram(Vec<Option<Vec<u16>>>),
    Disk {
        file: File,
        path: PathBuf,
        windows: Vec<Mutex<Window>>,
    },
    FitsDirect {
        sources: Vec<FitsFrameSource>,
        calibs: Vec<Arc<CalibrationContext>>,
        windows: Vec<Mutex<Window>>,
        packed: Vec<Option<Vec<u16>>>,
        scratch: Mutex<Vec<FitsReadScratch>>,
    },
}

/// Rows `[y0, y0 + rows)` of one frame, read from disk in one piece.
#[derive(Default)]
struct Window {
    y0: usize,
    rows: usize,
    data: Vec<u16>,
}

/// Checked out only during a refill, so storage scales with concurrent readers.
#[derive(Default)]
struct FitsReadScratch {
    raw: Vec<u8>,
    decoded: Vec<f32>,
}

/// Bytes of read-ahead rows held across all kept frames unless set otherwise.
const DEFAULT_READ_BUDGET: u64 = 2_000_000_000;

/// Extra rows above/below a `FitsDirect` read-ahead window so bad-pixel replacement (±2 rows)
/// sees the exact same calibrated neighbors as full-frame calibration.
const CALIB_MARGIN: usize = 2;
/// Rows that a window read decodes, calibrates and packs at a time (about 0.6 MB of f32 for a
/// 3840-pixel frame, with the margins), so that the work stays in the CPU cache.
const FITS_BLOCK_ROWS: usize = 32;

pub struct FrameStore {
    backing: Backing,
    pub width: usize,
    pub height: usize,
    /// Store slot of each frame in use, in stacking order (set by [`FrameStore::keep`]).
    order: Vec<usize>,
    /// Bytes of read-ahead rows across all kept frames (disk / FitsDirect backings).
    read_budget: u64,
    streamed_frames: usize,
}

impl FrameStore {
    /// `n` frame slots of `width x height` f16 pixels. `dir` holds the scratch file when
    /// `in_ram` is false.
    pub fn new(n: usize, width: usize, height: usize, in_ram: bool, dir: &Path) -> Result<Self> {
        let backing = if in_ram {
            Backing::Ram((0..n).map(|_| None).collect())
        } else {
            let path = dir.join(format!(".darkroom-stack-cache-{}.f16", std::process::id()));
            let file = OpenOptions::new()
                .read(true)
                .write(true)
                .create_new(true)
                .open(&path)
                .map_err(|e| StageError::new(format!("cannot create stack cache {}: {e}", path.display())))?;
            let bytes = (n as u64) * (width as u64) * (height as u64) * 2;
            file.set_len(bytes).map_err(|e| {
                let _ = std::fs::remove_file(&path);
                StageError::new(format!(
                    "cannot size the stack cache {} to {:.1} GB (disk full?): {e}",
                    path.display(),
                    bytes as f64 / 1e9
                ))
            })?;
            Backing::Disk {
                file,
                path,
                windows: (0..n).map(|_| Mutex::new(Window::default())).collect(),
            }
        };
        Ok(Self {
            backing,
            width,
            height,
            order: (0..n).collect(),
            read_budget: DEFAULT_READ_BUDGET,
            streamed_frames: n,
        })
    }

    /// Stream directly from the original FITS files with on-demand row-window calibration
    /// and a per-frame read-ahead cache. Writes zero temporary files to disk.
    pub fn new_fits_direct(
        sources: Vec<FitsFrameSource>,
        width: usize,
        height: usize,
        calib: Arc<CalibrationContext>,
    ) -> Self {
        Self::new_fits_direct_multi(sources, width, height, vec![calib])
    }

    /// Like [`Self::new_fits_direct`], supporting per-frame calibration contexts (e.g.
    /// per-temperature master darks across multi-night sessions).
    pub fn new_fits_direct_multi(
        sources: Vec<FitsFrameSource>,
        width: usize,
        height: usize,
        calibs: Vec<Arc<CalibrationContext>>,
    ) -> Self {
        let n = sources.len();
        Self {
            backing: Backing::FitsDirect {
                sources,
                calibs,
                windows: (0..n).map(|_| Mutex::new(Window::default())).collect(),
                packed: (0..n).map(|_| None).collect(),
                scratch: Mutex::new(Vec::new()),
            },
            width,
            height,
            order: (0..n).collect(),
            read_budget: DEFAULT_READ_BUDGET,
            streamed_frames: n,
        }
    }

    /// Bytes of rows the disk/FitsDirect backing may hold read ahead, across all kept frames.
    pub fn set_read_budget(&mut self, bytes: u64) {
        self.read_budget = bytes;
    }

    /// Rows read ahead per frame: the budget shared by the kept frames, at least `need`.
    fn read_ahead_rows(&self, need: usize) -> usize {
        let per_row = (self.streamed_frames.max(1) as u64) * (self.width as u64) * 2;
        let rows = (self.read_budget / per_row.max(1)) as usize;
        rows.max(need).min(self.height)
    }

    pub fn in_ram(&self) -> bool {
        matches!(self.backing, Backing::Ram(_))
    }

    fn frame_px(&self) -> usize {
        self.width * self.height
    }

    /// Store a calibrated frame in its original slot before selecting the kept frames.
    pub fn put(&mut self, slot: usize, data: Vec<u16>) -> Result<()> {
        if data.len() != self.frame_px() {
            return Err(StageError::new("stack cache: frame of the wrong size"));
        }
        match &mut self.backing {
            Backing::Ram(v) | Backing::FitsDirect { packed: v, .. } => {
                v[slot] = Some(data);
                Ok(())
            }
            Backing::Disk { file, .. } => {
                write_at(file, bytemuck::cast_slice(&data), slot_offset(slot, data.len()))
            }
        }
    }

    /// Write slot `slot` through a shared reference (disk backing only; used from rayon).
    pub fn put_shared(&self, slot: usize, data: &[u16]) -> Result<()> {
        match &self.backing {
            Backing::Disk { file, .. } => {
                write_at(file, bytemuck::cast_slice(data), slot_offset(slot, data.len()))
            }
            Backing::Ram(_) | Backing::FitsDirect { .. } => {
                Err(StageError::new("stack cache: put_shared only supported on disk backing"))
            }
        }
    }

    /// Keep only these slots, in this order; frames are then addressed 0..len().
    pub fn keep(&mut self, slots: &[usize]) {
        self.streamed_frames = slots.len();
        let packed = match &mut self.backing {
            Backing::Disk { windows, .. } => {
                windows.iter_mut().for_each(|w| *w = Mutex::default());
                None
            }
            Backing::FitsDirect { windows, packed, .. } => {
                windows.iter_mut().for_each(|w| *w = Mutex::default());
                self.streamed_frames = slots.iter().filter(|&&slot| packed[slot].is_none()).count();
                Some(packed)
            }
            Backing::Ram(packed) => Some(packed),
        };
        if let Some(packed) = packed {
            let mut keep = vec![false; packed.len()];
            for &slot in slots {
                keep[slot] = true;
            }
            for (frame, keep) in packed.iter_mut().zip(keep) {
                if !keep {
                    *frame = None;
                }
            }
        }
        self.order = slots.to_vec();
    }

    pub fn len(&self) -> usize {
        self.order.len()
    }

    pub fn is_empty(&self) -> bool {
        self.order.is_empty()
    }

    /// Copy rows `[y0 .. y0 + rows)` of kept frame `i` directly into `dst` (`rows * width` u16s).
    pub fn read_rows_into(&self, i: usize, y0: usize, rows: usize, dst: &mut [u16]) -> Result<()> {
        let slot = self.order[i];
        let npix = rows * self.width;
        if dst.len() != npix {
            return Err(StageError::new("stack cache: destination slice size mismatch"));
        }
        let (a, b) = (y0 * self.width, (y0 + rows) * self.width);
        if b > self.frame_px() {
            return Err(StageError::new("stack cache: rows outside the frame"));
        }
        match &self.backing {
            Backing::Ram(v) => {
                let f = v[slot]
                    .as_ref()
                    .ok_or_else(|| StageError::new("stack cache: frame was dropped"))?;
                dst.copy_from_slice(&f[a..b]);
                Ok(())
            }
            Backing::Disk { file, windows, .. } => {
                let mut win = windows[slot].lock().unwrap_or_else(|e| e.into_inner());
                if y0 < win.y0 || y0 + rows > win.y0 + win.rows {
                    let n = self.read_ahead_rows(rows);
                    let start = if win.rows > 0 && y0 < win.y0 {
                        (y0 + rows).saturating_sub(n)
                    } else {
                        y0.min(self.height - n)
                    };
                    win.data.resize(n * self.width, 0);
                    read_at(
                        file,
                        bytemuck::cast_slice_mut(&mut win.data),
                        slot_offset(slot, self.frame_px()) + (start * self.width) as u64 * 2,
                    )?;
                    win.y0 = start;
                    win.rows = n;
                }
                let off = (y0 - win.y0) * self.width;
                dst.copy_from_slice(&win.data[off..off + npix]);
                Ok(())
            }
            Backing::FitsDirect {
                sources,
                calibs,
                windows,
                packed,
                scratch,
            } => {
                if let Some(frame) = &packed[slot] {
                    dst.copy_from_slice(&frame[a..b]);
                    return Ok(());
                }
                let mut win = windows[slot].lock().unwrap_or_else(|e| e.into_inner());
                if y0 < win.y0 || y0 + rows > win.y0 + win.rows {
                    let n = self.read_ahead_rows(rows);
                    let start = if win.rows > 0 && y0 < win.y0 {
                        (y0 + rows).saturating_sub(n)
                    } else {
                        y0.min(self.height - n)
                    };
                    let src_y0 = start.saturating_sub(CALIB_MARGIN);
                    let src_y1 = (start + n + CALIB_MARGIN).min(self.height);
                    let src_rows = src_y1 - src_y0;

                    let src = &sources[slot];
                    // A failed refill must not expose a partially replaced old window.
                    win.rows = 0;
                    let mut buffers = scratch
                        .lock()
                        .unwrap_or_else(|e| e.into_inner())
                        .pop()
                        .unwrap_or_default();
                    let data = &mut win.data;
                    let FitsReadScratch { raw: raw_scratch, decoded: f32_scratch } = &mut buffers;
                    // Read the raw rows once, then decode, calibrate and pack them in blocks
                    // that stay in the CPU cache. Each block calibrates a 2-row margin, so
                    // the result is the same as calibrating the whole window.
                    let w = self.width;
                    let eb = (src.bitpix.unsigned_abs() / 8) as usize;
                    crate::profile::time(&crate::profile::RS_READ, || {
                        read_fits_rows_raw(&src.path, src.data_offset, src.bitpix, w, src_y0, src_rows, raw_scratch)
                    })?;
                    let calib = &calibs[src.calib_idx.min(calibs.len().saturating_sub(1))];
                    data.resize(n * w, 0);
                    let mut b0 = start;
                    while b0 < start + n {
                        let rows_b = FITS_BLOCK_ROWS.min(start + n - b0);
                        let bs0 = b0.saturating_sub(CALIB_MARGIN).max(src_y0);
                        let bs1 = (b0 + rows_b + CALIB_MARGIN).min(src_y1);
                        let bsrc = bs1 - bs0;
                        f32_scratch.resize(bsrc * w, 0.0);
                        crate::profile::time(&crate::profile::RS_CALIB, || -> Result<()> {
                            decode_pixels(
                                &raw_scratch[(bs0 - src_y0) * w * eb..(bs1 - src_y0) * w * eb],
                                src.bitpix,
                                src.bscale,
                                src.bzero,
                                f32_scratch,
                                &src.path,
                            )?;
                            calib.calibrate_cfa_rows(f32_scratch, bs0, bsrc, b0, rows_b);
                            Ok(())
                        })?;
                        let voff = (b0 - bs0) * w;
                        crate::profile::time(&crate::profile::RS_PACK, || {
                            pack_cfa_f16_into(
                                &f32_scratch[voff..voff + rows_b * w],
                                &mut data[(b0 - start) * w..(b0 - start + rows_b) * w],
                            )
                        });
                        b0 += rows_b;
                    }
                    scratch.lock().unwrap_or_else(|e| e.into_inner()).push(buffers);
                    win.y0 = start;
                    win.rows = n;
                }
                let off = (y0 - win.y0) * self.width;
                dst.copy_from_slice(&win.data[off..off + npix]);
                Ok(())
            }
        }
    }

    /// Rows `[y0 .. y0 + rows)` of frame `i` (an index into the kept frames).
    pub fn read_rows(&self, i: usize, y0: usize, rows: usize) -> Result<Vec<u16>> {
        let mut out = vec![0u16; rows * self.width];
        self.read_rows_into(i, y0, rows, &mut out)?;
        Ok(out)
    }
}

impl Drop for FrameStore {
    fn drop(&mut self) {
        if let Backing::Disk { path, .. } = &self.backing {
            let _ = std::fs::remove_file(path);
        }
    }
}

fn slot_offset(slot: usize, frame_px: usize) -> u64 {
    (slot as u64) * (frame_px as u64) * 2
}

#[cfg(unix)]
fn write_at(file: &File, buf: &[u8], off: u64) -> Result<()> {
    use std::os::unix::fs::FileExt;
    file.write_all_at(buf, off)
        .map_err(|e| StageError::new(format!("stack cache write failed: {e}")))
}

#[cfg(unix)]
fn read_at(file: &File, buf: &mut [u8], off: u64) -> Result<()> {
    use std::os::unix::fs::FileExt;
    file.read_exact_at(buf, off)
        .map_err(|e| StageError::new(format!("stack cache read failed: {e}")))
}

#[cfg(windows)]
fn write_at(file: &File, mut buf: &[u8], mut off: u64) -> Result<()> {
    use std::os::windows::fs::FileExt;
    while !buf.is_empty() {
        let n = file
            .seek_write(buf, off)
            .map_err(|e| StageError::new(format!("stack cache write failed: {e}")))?;
        if n == 0 {
            return Err(StageError::new("stack cache write failed: wrote 0 bytes"));
        }
        buf = &buf[n..];
        off += n as u64;
    }
    Ok(())
}

#[cfg(windows)]
fn read_at(file: &File, mut buf: &mut [u8], mut off: u64) -> Result<()> {
    use std::os::windows::fs::FileExt;
    while !buf.is_empty() {
        let n = file
            .seek_read(buf, off)
            .map_err(|e| StageError::new(format!("stack cache read failed: {e}")))?;
        if n == 0 {
            return Err(StageError::new(
                "stack cache read failed: unexpected end of file",
            ));
        }
        buf = &mut buf[n..];
        off += n as u64;
    }
    Ok(())
}
