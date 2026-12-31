//! Pure-Rust FITS primary-HDU reader (2D CFA and 3D RGB) and atomic 32-bit float writer.
//! Never propagates privacy-sensitive keywords (SITELAT, SITELONG, TELESCOP, etc.).

use std::collections::BTreeMap;
use std::fs::{self, File};
use std::io::{BufReader, BufWriter, Read, Write};
use std::path::Path;

use rayon::prelude::*;

use crate::error::{Result, StageError};
use crate::paths::temp_beside;

const BLOCK: usize = 2880;
const CARD: usize = 80;

#[derive(Debug, Clone, Default)]
pub struct FitsHeader {
    pub bitpix: i32,
    pub naxis: usize,
    pub width: usize,
    pub height: usize,
    pub channels: usize,
    pub bzero: f64,
    pub bscale: f64,
    pub data_offset: u64,
    pub cards: BTreeMap<String, String>,
    pub history: Vec<String>,
}

impl FitsHeader {
    pub fn get_str(&self, key: &str) -> Option<&str> {
        self.cards.get(key).map(|s| s.as_str())
    }

    pub fn get_f64(&self, key: &str) -> Option<f64> {
        self.cards
            .get(key)
            .and_then(|s| s.trim().parse::<f64>().ok())
            .filter(|v| v.is_finite())
    }

    pub fn set_str(&mut self, key: impl Into<String>, val: impl Into<String>) {
        self.cards.insert(key.into(), val.into());
    }

    pub fn set_f64(&mut self, key: impl Into<String>, val: f64) {
        self.cards.insert(key.into(), format!("{val:.10}"));
    }

    pub fn remove(&mut self, key: &str) {
        self.cards.remove(key);
    }

    pub fn add_history(&mut self, line: impl Into<String>) {
        self.history.push(line.into());
    }

    pub fn is_top_down(&self) -> bool {
        self.get_str("ROWORDER")
            .map(|s| s.trim().eq_ignore_ascii_case("TOP-DOWN"))
            .unwrap_or(false)
    }
}

#[derive(Debug, Clone)]
pub struct FitsImage {
    pub header: FitsHeader,
    /// Normalized to [0, 1] float32 (for 16-bit integer FITS, divided by 65535.0; for float32, kept as-is).
    /// Layout: channels * height * width (planar, matching Siril / astropy).
    pub data: Vec<f32>,
}

impl FitsImage {
    /// Convert planar `(3, H, W)` to interleaved `(H, W, 3)`.
    pub fn to_hwc(&self) -> Result<Vec<f32>> {
        if self.header.channels != 3 {
            return Err(StageError::new(format!(
                "expected a 3-channel RGB FITS, got {} channel(s)",
                self.header.channels
            )));
        }
        let npix = self.header.width * self.header.height;
        let r = &self.data[0..npix];
        let g = &self.data[npix..2 * npix];
        let b = &self.data[2 * npix..3 * npix];
        let mut out = vec![0.0f32; npix * 3];
        for i in 0..npix {
            out[i * 3] = r[i];
            out[i * 3 + 1] = g[i];
            out[i * 3 + 2] = b[i];
        }
        Ok(out)
    }
}

fn parse_card_value(raw: &str) -> String {
    let trimmed = raw.trim();
    if let Some(rest) = trimmed.strip_prefix('\'') {
        let mut out = String::new();
        let mut chars = rest.chars().peekable();
        while let Some(c) = chars.next() {
            if c == '\'' {
                if chars.peek() == Some(&'\'') {
                    chars.next();
                    out.push('\'');
                } else {
                    break;
                }
            } else {
                out.push(c);
            }
        }
        return out.trim_end().to_string();
    }
    let val = match trimmed.find('/') {
        Some(pos) => &trimmed[..pos],
        None => trimmed,
    };
    val.trim().to_string()
}

fn read_header_from<R: Read>(reader: &mut R, path: &Path) -> Result<FitsHeader> {
    let mut cards = BTreeMap::new();
    let mut history = Vec::new();
    let mut block = [0u8; BLOCK];
    let mut blocks = 0u64;
    let mut found_end = false;

    while !found_end {
        reader
            .read_exact(&mut block)
            .map_err(|e| StageError::new(format!("read FITS header {}: {e}", path.display())))?;
        blocks += 1;
        for chunk in block.chunks_exact(CARD) {
            // FITS headers are ASCII; other bytes (seen from some capture software) are
            // replaced so that slicing at fixed byte columns can never split a character.
            let ascii: Vec<u8> = chunk.iter().map(|&c| if c.is_ascii() { c } else { b'?' }).collect();
            let line = std::str::from_utf8(&ascii).expect("ASCII is valid UTF-8");
            let key = line[..8].trim();
            if key == "END" {
                found_end = true;
                break;
            }
            if key == "HISTORY" {
                let h = line[8..].trim();
                if !h.is_empty() {
                    history.push(h.to_string());
                }
                continue;
            }
            if &chunk[8..10] == b"= " {
                let val = parse_card_value(&line[10..]);
                cards.insert(key.to_string(), val);
            }
        }
    }

    let bitpix = cards
        .get("BITPIX")
        .and_then(|s| s.parse::<i32>().ok())
        .ok_or_else(|| StageError::new(format!("{}: missing BITPIX", path.display())))?;
    let naxis = cards
        .get("NAXIS")
        .and_then(|s| s.parse::<usize>().ok())
        .ok_or_else(|| StageError::new(format!("{}: missing NAXIS", path.display())))?;
    let width = cards
        .get("NAXIS1")
        .and_then(|s| s.parse::<usize>().ok())
        .unwrap_or(0);
    let height = cards
        .get("NAXIS2")
        .and_then(|s| s.parse::<usize>().ok())
        .unwrap_or(0);
    if naxis >= 2 && (width == 0 || height == 0) {
        return Err(StageError::new(format!("{}: missing or zero NAXIS1/NAXIS2", path.display())));
    }
    let channels = if naxis >= 3 {
        cards
            .get("NAXIS3")
            .and_then(|s| s.parse::<usize>().ok())
            .unwrap_or(1)
    } else {
        1
    };
    let bzero = cards
        .get("BZERO")
        .and_then(|s| s.parse::<f64>().ok())
        .unwrap_or(0.0);
    let bscale = cards
        .get("BSCALE")
        .and_then(|s| s.parse::<f64>().ok())
        .unwrap_or(1.0);

    Ok(FitsHeader {
        bitpix,
        naxis,
        width,
        height,
        channels,
        bzero,
        bscale,
        data_offset: blocks * (BLOCK as u64),
        cards,
        history,
    })
}

/// Read only the primary FITS header without reading pixel data (fast for surveys).
pub fn read_header(path: &Path) -> Result<FitsHeader> {
    let f = File::open(path)
        .map_err(|e| StageError::new(format!("cannot open {}: {e}", path.display())))?;
    let mut reader = BufReader::with_capacity(16 * 1024, f);
    read_header_from(&mut reader, path)
}

pub fn read_fits(path: &Path) -> Result<FitsImage> {
    let mut raw = Vec::new();
    let mut data = Vec::new();
    let header = read_fits_into(path, &mut raw, &mut data)?;
    Ok(FitsImage { header, data })
}

/// Read a FITS image reusing caller-provided `raw` and `data` scratch buffers
/// (eliminates per-frame `mmap`/page-fault overhead in tight parallel loops).
pub fn read_fits_into(
    path: &Path,
    raw: &mut Vec<u8>,
    data: &mut Vec<f32>,
) -> Result<FitsHeader> {
    let header = read_fits_raw(path, raw)?;
    let npix = header.width * header.height * header.channels;
    data.resize(npix, 0.0);
    decode_pixels(raw, header.bitpix, header.bscale, header.bzero, data, path)?;
    Ok(header)
}

/// Reads the header and the raw big-endian pixel bytes of a FITS file into `raw`, without
/// decoding them (see `decode_pixels`).
pub fn read_fits_raw(path: &Path, raw: &mut Vec<u8>) -> Result<FitsHeader> {
    let f = File::open(path)
        .map_err(|e| StageError::new(format!("cannot open {}: {e}", path.display())))?;
    let mut reader = BufReader::with_capacity(1 << 20, f);
    let header = read_header_from(&mut reader, path)?;
    if header.naxis < 2 || header.naxis > 3 {
        return Err(StageError::new(format!(
            "{}: expected NAXIS 2 or 3, got {}",
            path.display(),
            header.naxis
        )));
    }
    let npix = header
        .width
        .checked_mul(header.height)
        .and_then(|v| v.checked_mul(header.channels))
        .ok_or_else(|| StageError::new(format!("{}: image dimensions overflow", path.display())))?;
    let elem_bytes = (header.bitpix.unsigned_abs() / 8) as usize;
    let total_bytes = npix
        .checked_mul(elem_bytes)
        .ok_or_else(|| StageError::new(format!("{}: byte count overflow", path.display())))?;
    // A damaged header must not make us allocate more than the file can hold
    if let Ok(meta) = std::fs::metadata(path) {
        if (total_bytes as u64) > meta.len() {
            return Err(StageError::new(format!(
                "{}: header says {total_bytes} bytes of pixels but the file has {} bytes (truncated or damaged)",
                path.display(),
                meta.len()
            )));
        }
    }
    raw.resize(total_bytes, 0);
    reader
        .read_exact(raw)
        .map_err(|e| StageError::new(format!("read pixels {}: {e}", path.display())))?;

    Ok(header)
}

/// Decode raw big-endian FITS pixel bytes into normalized `f32` values (`[0, 1]` for integer BITPIX).
pub fn decode_pixels(
    raw: &[u8],
    bitpix: i32,
    bscale: f64,
    bzero: f64,
    out: &mut [f32],
    path: &Path,
) -> Result<()> {
    match bitpix {
        16 if bscale == 1.0 && bzero == 32768.0 => {
            // Fast path for standard unsigned 16-bit astronomical FITS (bit-exact with f64 formula).
            #[cfg(target_arch = "aarch64")]
            {
                use std::arch::aarch64::*;
                let n = out.len().min(raw.len() / 2);
                let chunks = n / 8;
                unsafe {
                    let xor_mask = vdupq_n_u16(0x8000);
                    let denom = vdupq_n_f32(65535.0_f32);
                    let mut rp = raw.as_ptr();
                    let mut op = out.as_mut_ptr();
                    for _ in 0..chunks {
                        let bytes = vld1q_u8(rp);
                        let swapped = vreinterpretq_u16_u8(vrev16q_u8(bytes));
                        let u = veorq_u16(swapped, xor_mask);
                        let lo_f = vdivq_f32(vcvtq_f32_u32(vmovl_u16(vget_low_u16(u))), denom);
                        let hi_f = vdivq_f32(vcvtq_f32_u32(vmovl_u16(vget_high_u16(u))), denom);
                        vst1q_f32(op, lo_f);
                        vst1q_f32(op.add(4), hi_f);
                        rp = rp.add(16);
                        op = op.add(8);
                    }
                }
                for i in (chunks * 8)..n {
                    let u = u16::from_be_bytes([raw[i * 2], raw[i * 2 + 1]]) ^ 0x8000;
                    out[i] = (u as f32) / 65535.0_f32;
                }
            }
            #[cfg(not(target_arch = "aarch64"))]
            {
                for (dst, b) in out.iter_mut().zip(raw.chunks_exact(2)) {
                    let u = u16::from_be_bytes([b[0], b[1]]) ^ 0x8000;
                    *dst = (u as f32) / 65535.0_f32;
                }
            }
        }
        16 if bscale == 1.0 && bzero == 0.0 => {
            for (dst, b) in out.iter_mut().zip(raw.chunks_exact(2)) {
                *dst = (i16::from_be_bytes([b[0], b[1]]) as f32) / 65535.0_f32;
            }
        }
        16 => {
            let inv = 1.0_f64 / 65535.0;
            for (dst, b) in out.iter_mut().zip(raw.chunks_exact(2)) {
                let v = i16::from_be_bytes([b[0], b[1]]) as f64;
                *dst = ((v * bscale + bzero) * inv) as f32;
            }
        }
        8 => {
            let inv = 1.0_f64 / 255.0;
            for (dst, &b) in out.iter_mut().zip(raw.iter()) {
                *dst = (((b as f64) * bscale + bzero) * inv) as f32;
            }
        }
        -32 if bscale == 1.0 && bzero == 0.0 => {
            if out.len() >= 1_000_000 {
                out.par_iter_mut()
                    .zip(raw.par_chunks_exact(4))
                    .for_each(|(dst, b)| {
                        *dst = f32::from_be_bytes([b[0], b[1], b[2], b[3]]);
                    });
            } else {
                for (dst, b) in out.iter_mut().zip(raw.chunks_exact(4)) {
                    *dst = f32::from_be_bytes([b[0], b[1], b[2], b[3]]);
                }
            }
        }
        -32 => {
            for (dst, b) in out.iter_mut().zip(raw.chunks_exact(4)) {
                let v = f32::from_be_bytes([b[0], b[1], b[2], b[3]]) as f64;
                *dst = (v * bscale + bzero) as f32;
            }
        }
        -64 => {
            for (dst, b) in out.iter_mut().zip(raw.chunks_exact(8)) {
                let v = f64::from_be_bytes([b[0], b[1], b[2], b[3], b[4], b[5], b[6], b[7]]);
                *dst = (v * bscale + bzero) as f32;
            }
        }
        bp => {
            return Err(StageError::new(format!(
                "{}: unsupported BITPIX {bp}",
                path.display()
            )));
        }
    }
    Ok(())
}

/// Read rows `[y0 .. y0 + rows)` of a 2D FITS file directly into `out` (`rows * width` floats).
#[allow(clippy::too_many_arguments)]
pub fn read_fits_rows(
    path: &Path,
    data_offset: u64,
    bitpix: i32,
    bscale: f64,
    bzero: f64,
    width: usize,
    y0: usize,
    rows: usize,
    raw_scratch: &mut Vec<u8>,
    out: &mut [f32],
) -> Result<()> {
    if out.len() != rows * width {
        return Err(StageError::new("read_fits_rows: output slice size mismatch"));
    }
    read_fits_rows_raw(path, data_offset, bitpix, width, y0, rows, raw_scratch)?;
    decode_pixels(raw_scratch, bitpix, bscale, bzero, out, path)
}

/// Reads the raw big-endian bytes of rows `[y0, y0 + rows)` into `raw_scratch`, without
/// decoding them (see `decode_pixels`).
pub fn read_fits_rows_raw(
    path: &Path,
    data_offset: u64,
    bitpix: i32,
    width: usize,
    y0: usize,
    rows: usize,
    raw_scratch: &mut Vec<u8>,
) -> Result<()> {
    use std::io::{Seek, SeekFrom};
    let elem_bytes = (bitpix.unsigned_abs() / 8) as usize;
    let npix = rows * width;
    let nbytes = npix * elem_bytes;
    let byte_off = data_offset + (y0 as u64) * (width as u64) * (elem_bytes as u64);
    raw_scratch.resize(nbytes, 0);
    let mut f = File::open(path)
        .map_err(|e| StageError::new(format!("cannot open {}: {e}", path.display())))?;
    f.seek(SeekFrom::Start(byte_off))
        .map_err(|e| StageError::new(format!("seek {}: {e}", path.display())))?;
    f.read_exact(raw_scratch)
        .map_err(|e| StageError::new(format!("read rows {}: {e}", path.display())))?;
    Ok(())
}

fn push_card(buf: &mut Vec<u8>, card: &str) {
    let mut bytes = [b' '; CARD];
    let src = card.as_bytes();
    let n = src.len().min(CARD);
    bytes[..n].copy_from_slice(&src[..n]);
    buf.extend_from_slice(&bytes);
}

fn fmt_str_card(key: &str, val: &str) -> String {
    let escaped = val.replace('\'', "''");
    let padded = if escaped.len() < 8 {
        format!("{escaped:<8}")
    } else {
        escaped
    };
    format!("{key:<8}= '{padded}'")
}

fn fmt_int_card(key: &str, val: usize) -> String {
    format!("{key:<8}= {val:>20}")
}

fn fmt_f64_card(key: &str, val: f64) -> String {
    format!("{key:<8}= {val:>20.10}")
}

/// Privacy-safe string keywords preserved across pipeline stages.
const SAFE_STR_KEYS: &[&str] = &[
    "ROWORDER", "OBJECT", "FILTER", "DATE-OBS", "BAYERPAT", "CTYPE1", "CTYPE2", "CUNIT1",
    "CUNIT2", "RADESYS",
];

/// Privacy-safe numeric keywords preserved across pipeline stages (including WCS).
const SAFE_NUM_KEYS: &[&str] = &[
    "EXPTIME", "EXPOSURE", "LIVETIME", "STACKCNT", "DRIZZLE", "FOCALLEN", "XPIXSZ", "YPIXSZ", "RA", "DEC",
    "GAIN", "OFFSET", "CCD-TEMP", "EQUINOX", "CRVAL1", "CRVAL2", "CRPIX1", "CRPIX2", "CDELT1",
    "CDELT2", "CD1_1", "CD1_2", "CD2_1", "CD2_2", "PC1_1", "PC1_2", "PC2_1", "PC2_2", "CROTA1",
    "CROTA2", "PLTSOLVD",
];

fn build_header_bytes(
    width: usize,
    height: usize,
    channels: usize,
    ref_header: Option<&FitsHeader>,
    extra_history: &[String],
    stack_count: Option<usize>,
) -> Vec<u8> {
    let mut hdr = Vec::with_capacity(BLOCK);
    push_card(&mut hdr, "SIMPLE  =                    T / file does conform to FITS standard");
    push_card(&mut hdr, "BITPIX  =                  -32 / IEEE single precision floating point");
    if channels == 1 {
        push_card(&mut hdr, "NAXIS   =                    2 / number of data axes");
        push_card(&mut hdr, &fmt_int_card("NAXIS1", width));
        push_card(&mut hdr, &fmt_int_card("NAXIS2", height));
    } else {
        push_card(&mut hdr, "NAXIS   =                    3 / number of data axes");
        push_card(&mut hdr, &fmt_int_card("NAXIS1", width));
        push_card(&mut hdr, &fmt_int_card("NAXIS2", height));
        push_card(&mut hdr, &fmt_int_card("NAXIS3", channels));
    }
    push_card(&mut hdr, "EXTEND  =                    T / FITS dataset may contain extensions");
    push_card(&mut hdr, "BZERO   =                  0.0 / offset data range");
    push_card(&mut hdr, "BSCALE  =                  1.0 / default scaling factor");

    if let Some(sc) = stack_count {
        push_card(&mut hdr, &fmt_int_card("STACKCNT", sc));
    }

    if let Some(rh) = ref_header {
        for &key in SAFE_STR_KEYS {
            if let Some(v) = rh.get_str(key) {
                push_card(&mut hdr, &fmt_str_card(key, v));
            }
        }
        if let Some(sc) = stack_count {
            if let Some(e) = rh.get_f64("EXPTIME").or_else(|| rh.get_f64("EXPOSURE")) {
                push_card(&mut hdr, &fmt_f64_card("EXPTIME", e));
                push_card(&mut hdr, &fmt_f64_card("LIVETIME", e * (sc as f64)));
            }
        }
        for &key in SAFE_NUM_KEYS {
            if stack_count.is_some() && matches!(key, "STACKCNT" | "EXPTIME" | "EXPOSURE" | "LIVETIME") {
                continue;
            }
            if key == "PLTSOLVD" {
                if let Some(v) = rh.get_str(key) {
                    if v == "T" || v == "F" {
                        push_card(&mut hdr, &format!("{key:<8}= {:>20}", v));
                    }
                }
                continue;
            }
            if let Some(v) = rh.get_f64(key) {
                if key == "STACKCNT" {
                    push_card(&mut hdr, &fmt_int_card(key, v.round() as usize));
                } else {
                    push_card(&mut hdr, &fmt_f64_card(key, v));
                }
            }
        }
        // Without these, Siril 1.4.4 writes a pixel size of 1e-9 µm when it solves and saves the
        // stack, and runs out of memory on the next solve.
        for key in ["XBINNING", "YBINNING"] {
            let binning = rh.get_f64(key).filter(|b| *b >= 1.0).unwrap_or(1.0);
            push_card(&mut hdr, &fmt_int_card(key, binning.round() as usize));
        }
        for h in &rh.history {
            push_card(&mut hdr, &format!("HISTORY {h}"));
        }
    }
    for line in extra_history {
        push_card(&mut hdr, &format!("HISTORY {line}"));
    }
    push_card(&mut hdr, "END");
    while hdr.len() % BLOCK != 0 {
        hdr.push(b' ');
    }
    hdr
}

fn write_planes_atomic(
    path: &Path,
    width: usize,
    height: usize,
    planes: &[&[f32]],
    hdr: &[u8],
) -> Result<()> {
    let npix = width * height;
    for p in planes {
        if p.len() != npix {
            return Err(StageError::new(
                "plane buffer length mismatch when writing FITS",
            ));
        }
    }
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)?;
        }
    }
    let tmp = temp_beside(path);
    let write_res = (|| -> Result<()> {
        let f = File::create(&tmp)?;
        let mut w = BufWriter::with_capacity(4 << 20, f);
        w.write_all(hdr)?;
        let mut be_words: Vec<u32> = vec![0u32; npix];
        for plane in planes {
            if npix >= 262_144 {
                be_words
                    .par_iter_mut()
                    .zip(plane.par_iter())
                    .for_each(|(dst, &v)| {
                        let clean = if v.is_finite() { v } else { 0.0 };
                        *dst = clean.to_bits().to_be();
                    });
            } else {
                for (dst, &v) in be_words.iter_mut().zip(plane.iter()) {
                    let clean = if v.is_finite() { v } else { 0.0 };
                    *dst = clean.to_bits().to_be();
                }
            }
            w.write_all(bytemuck::cast_slice(&be_words))?;
        }
        let data_bytes = planes.len() * npix * 4;
        let pad = (BLOCK - (data_bytes % BLOCK)) % BLOCK;
        if pad > 0 {
            w.write_all(&vec![0u8; pad])?;
        }
        w.flush()?;
        Ok(())
    })();
    if let Err(e) = write_res {
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    if let Err(e) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(StageError::new(format!(
            "rename {} -> {}: {e}",
            tmp.display(),
            path.display()
        )));
    }
    Ok(())
}

/// Write a 32-bit float planar RGB FITS (`(3, height, width)`) atomically.
pub fn write_rgb_f32_fits(
    path: &Path,
    width: usize,
    height: usize,
    r: &[f32],
    g: &[f32],
    b: &[f32],
    ref_header: Option<&FitsHeader>,
    stack_count: Option<usize>,
    history: &[String],
) -> Result<()> {
    let hdr = build_header_bytes(width, height, 3, ref_header, history, stack_count);
    write_planes_atomic(path, width, height, &[r, g, b], &hdr)
}

/// Write a 32-bit float RGB FITS from interleaved `(H, W, 3)` data atomically.
pub fn write_hwc_f32_fits(
    path: &Path,
    width: usize,
    height: usize,
    hwc: &[f32],
    ref_header: Option<&FitsHeader>,
    history: &[String],
) -> Result<()> {
    let npix = width * height;
    if hwc.len() != npix * 3 {
        return Err(StageError::new("HWC buffer length mismatch when writing FITS"));
    }
    let mut r = vec![0.0f32; npix];
    let mut g = vec![0.0f32; npix];
    let mut b = vec![0.0f32; npix];
    for i in 0..npix {
        r[i] = hwc[i * 3];
        g[i] = hwc[i * 3 + 1];
        b[i] = hwc[i * 3 + 2];
    }
    write_rgb_f32_fits(path, width, height, &r, &g, &b, ref_header, None, history)
}

/// Write a 32-bit float 2D monochrome / CFA FITS (`(height, width)`) atomically.
pub fn write_mono_f32_fits(
    path: &Path,
    width: usize,
    height: usize,
    data: &[f32],
    ref_header: Option<&FitsHeader>,
    stack_count: Option<usize>,
    history: &[String],
) -> Result<()> {
    let hdr = build_header_bytes(width, height, 1, ref_header, history, stack_count);
    write_planes_atomic(path, width, height, &[data], &hdr)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn roundtrip_rgb_and_privacy_filter() {
        let dir = std::env::temp_dir().join(format!("darkroom-fits-test-{}", std::process::id()));
        let _ = fs::create_dir_all(&dir);
        let p = dir.join("test.fit");
        let mut rh = FitsHeader::default();
        rh.set_str("OBJECT", "M 31");
        rh.set_str("SITELAT", "40.0");
        rh.set_str("TELESCOP", "MySecretDevice");
        rh.set_f64("EXPTIME", 30.0);
        let r = vec![0.1, 0.2, 0.3, 0.4];
        let g = vec![0.2, 0.3, 0.4, 0.5];
        let b = vec![0.3, 0.4, 0.5, 0.6];
        write_rgb_f32_fits(&p, 2, 2, &r, &g, &b, Some(&rh), Some(10), &["test".into()]).unwrap();

        let img = read_fits(&p).unwrap();
        assert_eq!(img.header.width, 2);
        assert_eq!(img.header.height, 2);
        assert_eq!(img.header.channels, 3);
        assert_eq!(img.header.get_str("OBJECT"), Some("M 31"));
        assert_eq!(img.header.get_str("SITELAT"), None);
        assert_eq!(img.header.get_str("TELESCOP"), None);
        assert_eq!(img.header.get_f64("STACKCNT"), Some(10.0));
        assert_eq!(img.header.get_f64("LIVETIME"), Some(300.0));
        assert_eq!(img.header.get_f64("XBINNING"), Some(1.0));
        assert_eq!(img.header.get_f64("YBINNING"), Some(1.0));
        assert!((img.data[0] - 0.1).abs() < 1e-6);
        assert!((img.data[11] - 0.6).abs() < 1e-6);
        let _ = fs::remove_dir_all(&dir);
    }
}
