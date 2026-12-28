//! Cross-platform GPU compute backend via `wgpu` (Metal on macOS, DX12 on Windows, Vulkan on Windows/Linux).
//!
//! Architecture:
//! - Fused shared-memory RCD debayer (`rcd_debayer_batch`) in 3D batches of `BATCH_FRAMES`,
//!   writing f16-packed RGB (`8 B/px`) with zero intermediate `green_band` buffer.
//! - Batched 3D homography warp (`warp_rgb_batch`) writing f16-packed SIMDgroup-tiled AoSoA
//!   `strip_all` (`8 B/px`, 32-pixel tiles) so all `n_frames` for a 32-pixel SIMDgroup stay
//!   L2-cache resident across all Winsorized sigma-clipping iterations.
//! - Single storage buffer per group for all `DebayerParams`/`WarpParams` + dynamic uniform
//!   offset for `BatchUniform` (zero per-frame buffer or bind-group allocations).
//! - Overlapped CPU strip prefetch with GPU execution and single-poll 3-channel readback.

use bytemuck::{Pod, Zeroable};
use rayon::prelude::*;
use wgpu::util::DeviceExt;

use crate::calib::BayerPattern;
use crate::error::{Result, StageError};
use crate::register::{Canvas, Homography};
use crate::stack::{source_band_for_strip, source_band_for_strip_scaled, Interp};

/// Rows above and below each source band also uploaded, so debayer reads near the band edge
/// see real rows (the band itself is already padded by 6 rows for the warp).
const CFA_MARGIN: usize = 8;

/// Number of frames debayered and warped concurrently in a single 3D GPU dispatch.
const BATCH_FRAMES: usize = 8;

#[repr(C)]
#[derive(Clone, Copy, Pod, Zeroable)]
struct DebayerParams {
    src_w: u32,
    src_h: u32,
    band_y0: u32,
    band_h: u32,
    bayer: u32,
    cfa_y0: u32,
    cfa_h: u32,
    cfa_word_offset: u32,
}

#[repr(C)]
#[derive(Clone, Copy, Pod, Zeroable)]
struct WarpParams {
    src_w: u32,
    src_h: u32,
    band_y0: u32,
    band_h: u32,
    out_w: u32,
    strip_h: u32,
    y0: u32,
    interp: u32,
    ox: i32,
    oy: i32,
    frame_idx: u32,
    n_frames: u32,
    h00: f32, h01: f32, h02: f32, _p1: f32,
    h10: f32, h11: f32, h12: f32, _p2: f32,
    h20: f32, h21: f32, h22: f32, _p3: f32,
    scale_r: f32, scale_g: f32, scale_b: f32, _p4: f32,
    offset_r: f32, offset_g: f32, offset_b: f32, feather_px: f32,
}

#[repr(C)]
#[derive(Clone, Copy, Pod, Zeroable)]
struct BatchUniform {
    batch_start: u32,
    batch_len: u32,
    rgb_stride: u32,
    _pad: u32,
}

#[repr(C)]
#[derive(Clone, Copy, Pod, Zeroable)]
struct StackParams {
    n_frames: u32,
    n_pixels: u32,
    sigma_low: f32,
    sigma_high: f32,
    max_iters: u32,
    _pad0: u32,
    _pad1: u32,
    _pad2: u32,
}

#[repr(C)]
#[derive(Clone, Copy, Pod, Zeroable)]
struct DrizzleParams {
    src_w: u32,
    src_h: u32,
    cfa_y0: u32,
    cfa_h: u32,
    cfa_word_offset: u32,
    bayer: u32,
    out_w: u32,
    strip_h: u32,
    y0: u32,
    frame_idx: u32,
    n_frames: u32,
    _pad0: u32,
    ox: i32,
    oy: i32,
    inv_scale: f32,
    pixfrac: f32,
    h00: f32, h01: f32, h02: f32, _p1: f32,
    h10: f32, h11: f32, h12: f32, _p2: f32,
    h20: f32, h21: f32, h22: f32, _p3: f32,
    scale_r: f32, scale_g: f32, scale_b: f32, _p4: f32,
    offset_r: f32, offset_g: f32, offset_b: f32, feather_px: f32,
}

fn force_staged_cfa() -> bool {
    std::env::var("EIRIN_STACK_STACK_UPLOAD").as_deref() == Ok("staged")
}

// Retrying the strip loop is expensive. Only an explicit upload/device failure
// can benefit from changing buffers. In particular, never retry a frame read.
enum StripError {
    RetryStaged(StageError),
    Fatal(StageError),
}

impl StripError {
    fn retry(message: impl Into<String>) -> Self {
        Self::RetryStaged(StageError::new(message))
    }
}

impl From<StageError> for StripError {
    fn from(error: StageError) -> Self {
        Self::Fatal(error)
    }
}

type StripResult<T> = std::result::Result<T, StripError>;

pub struct GpuStacker {
    pub adapter_name: String,
    pub backend_name: String,
    pub max_storage_binding: u64,
    offset_align: u64,
    uniform_align: u64,
    max_buffer: u64,
    #[cfg(test)]
    pub(crate) test_cfa_group_cap: Option<u64>,
    #[cfg(test)]
    pub(crate) test_fail_shared_upload: Option<usize>,
    device: wgpu::Device,
    queue: wgpu::Queue,
    debayer_bgl: wgpu::BindGroupLayout,
    warp_bgl: wgpu::BindGroupLayout,
    drizzle_bgl: wgpu::BindGroupLayout,
    debayer_pipeline: wgpu::ComputePipeline,
    warp_pipeline: wgpu::ComputePipeline,
    stack_pipeline: wgpu::ComputePipeline,
    drizzle_pipeline: wgpu::ComputePipeline,
    drizzle_stack_pipeline: wgpu::ComputePipeline,
}

/// Probe whether a hardware GPU adapter is available (used by `eirin-stack doctor`).
pub fn probe_gpu() -> Option<(String, String)> {
    let instance = wgpu::Instance::default();
    let adapter = pollster::block_on(instance.request_adapter(&wgpu::RequestAdapterOptions {
        power_preference: wgpu::PowerPreference::HighPerformance,
        compatible_surface: None,
        force_fallback_adapter: false,
    }))?;
    let info = adapter.get_info();
    if info.device_type == wgpu::DeviceType::Cpu {
        return None;
    }
    Some((info.name, format!("{:?}", info.backend)))
}

impl GpuStacker {
    pub fn try_new() -> Result<Self> {
        let instance = wgpu::Instance::default();
        let request_adapter = || {
            let adapter =
                pollster::block_on(instance.request_adapter(&wgpu::RequestAdapterOptions {
                    power_preference: wgpu::PowerPreference::HighPerformance,
                    compatible_surface: None,
                    force_fallback_adapter: false,
                }))
                .ok_or_else(|| StageError::new("no hardware GPU adapter found via wgpu"))?;
            let info = adapter.get_info();
            // Software adapters are slower than the Rayon stacker. WARP also
            // crashed in the stack shaders on Windows CI.
            if info.device_type == wgpu::DeviceType::Cpu {
                return Err(StageError::new(format!(
                    "wgpu found only a software adapter ({}), not a GPU",
                    info.name
                )));
            }
            Ok(adapter)
        };
        let adapter = request_adapter()?;
        let info = adapter.get_info();
        let storage_mapping = wgpu::Features::MAPPABLE_PRIMARY_BUFFERS;
        let features = if cfg!(all(target_os = "macos", target_arch = "aarch64"))
            && info.backend == wgpu::Backend::Metal
            && !force_staged_cfa()
            && adapter.features().contains(storage_mapping)
        {
            storage_mapping
        } else {
            wgpu::Features::empty()
        };

        let request_device = |adapter: &wgpu::Adapter, required_features| {
            let limits = adapter.limits();
            pollster::block_on(adapter.request_device(
                &wgpu::DeviceDescriptor {
                    label: Some("darkroom-wgpu"),
                    required_features,
                    required_limits: wgpu::Limits {
                        max_storage_buffer_binding_size: limits.max_storage_buffer_binding_size,
                        max_buffer_size: limits.max_buffer_size,
                        ..wgpu::Limits::default()
                    },
                    memory_hints: wgpu::MemoryHints::Performance,
                },
                None,
            ))
        };
        let (adapter, device, queue) = match request_device(&adapter, features) {
            Ok((device, queue)) => (adapter, device, queue),
            Err(e) if features.is_empty() => {
                return Err(StageError::new(format!("wgpu request_device failed: {e}")));
            }
            Err(_) => {
                let retry_adapter = request_adapter()?;
                let (device, queue) = request_device(&retry_adapter, wgpu::Features::empty())
                    .map_err(|e| StageError::new(format!("wgpu staged device unavailable: {e}")))?;
                (retry_adapter, device, queue)
            }
        };
        let info = adapter.get_info();
        let adapter_limits = adapter.limits();

        let shader = device.create_shader_module(wgpu::ShaderModuleDescriptor {
            label: Some("stack.wgsl"),
            source: wgpu::ShaderSource::Wgsl(include_str!("../shaders/stack.wgsl").into()),
        });

        let batch_bgl_entries = |ro_b0: bool| -> [wgpu::BindGroupLayoutEntry; 4] {
            let _ = ro_b0;
            [
                wgpu::BindGroupLayoutEntry {
                    binding: 0,
                    visibility: wgpu::ShaderStages::COMPUTE,
                    ty: wgpu::BindingType::Buffer {
                        ty: wgpu::BufferBindingType::Storage { read_only: true },
                        has_dynamic_offset: false,
                        min_binding_size: None,
                    },
                    count: None,
                },
                wgpu::BindGroupLayoutEntry {
                    binding: 1,
                    visibility: wgpu::ShaderStages::COMPUTE,
                    ty: wgpu::BindingType::Buffer {
                        ty: wgpu::BufferBindingType::Storage { read_only: false },
                        has_dynamic_offset: false,
                        min_binding_size: None,
                    },
                    count: None,
                },
                wgpu::BindGroupLayoutEntry {
                    binding: 2,
                    visibility: wgpu::ShaderStages::COMPUTE,
                    ty: wgpu::BindingType::Buffer {
                        ty: wgpu::BufferBindingType::Storage { read_only: true },
                        has_dynamic_offset: false,
                        min_binding_size: None,
                    },
                    count: None,
                },
                wgpu::BindGroupLayoutEntry {
                    binding: 3,
                    visibility: wgpu::ShaderStages::COMPUTE,
                    ty: wgpu::BindingType::Buffer {
                        ty: wgpu::BufferBindingType::Uniform,
                        has_dynamic_offset: true,
                        min_binding_size: std::num::NonZeroU64::new(
                            std::mem::size_of::<BatchUniform>() as u64,
                        ),
                    },
                    count: None,
                },
            ]
        };

        let debayer_bgl = device.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
            label: Some("debayer_bgl"),
            entries: &batch_bgl_entries(true),
        });
        let warp_bgl = device.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
            label: Some("warp_bgl"),
            entries: &batch_bgl_entries(true),
        });
        let drizzle_bgl = device.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
            label: Some("drizzle_bgl"),
            entries: &batch_bgl_entries(true),
        });

        let debayer_pl = device.create_pipeline_layout(&wgpu::PipelineLayoutDescriptor {
            label: Some("debayer_pl"),
            bind_group_layouts: &[&debayer_bgl],
            push_constant_ranges: &[],
        });
        let warp_pl = device.create_pipeline_layout(&wgpu::PipelineLayoutDescriptor {
            label: Some("warp_pl"),
            bind_group_layouts: &[&warp_bgl],
            push_constant_ranges: &[],
        });
        let drizzle_pl = device.create_pipeline_layout(&wgpu::PipelineLayoutDescriptor {
            label: Some("drizzle_pl"),
            bind_group_layouts: &[&drizzle_bgl],
            push_constant_ranges: &[],
        });

        let debayer_pipeline = device.create_compute_pipeline(&wgpu::ComputePipelineDescriptor {
            label: Some("rcd_debayer_batch"),
            layout: Some(&debayer_pl),
            module: &shader,
            entry_point: Some("rcd_debayer_batch"),
            compilation_options: Default::default(),
            cache: None,
        });
        let warp_pipeline = device.create_compute_pipeline(&wgpu::ComputePipelineDescriptor {
            label: Some("warp_rgb_batch"),
            layout: Some(&warp_pl),
            module: &shader,
            entry_point: Some("warp_rgb_batch"),
            compilation_options: Default::default(),
            cache: None,
        });
        let stack_pipeline = device.create_compute_pipeline(&wgpu::ComputePipelineDescriptor {
            label: Some("winsorized_stack_strip"),
            layout: None,
            module: &shader,
            entry_point: Some("winsorized_stack_strip"),
            compilation_options: Default::default(),
            cache: None,
        });
        let drizzle_pipeline = device.create_compute_pipeline(&wgpu::ComputePipelineDescriptor {
            label: Some("drizzle_cfa_batch"),
            layout: Some(&drizzle_pl),
            module: &shader,
            entry_point: Some("drizzle_cfa_batch"),
            compilation_options: Default::default(),
            cache: None,
        });
        let drizzle_stack_pipeline =
            device.create_compute_pipeline(&wgpu::ComputePipelineDescriptor {
                label: Some("drizzle_stack_strip"),
                layout: None,
                module: &shader,
                entry_point: Some("drizzle_stack_strip"),
                compilation_options: Default::default(),
                cache: None,
            });

        let lim = device.limits();
        Ok(Self {
            adapter_name: info.name,
            backend_name: format!("{:?}", info.backend),
            max_storage_binding: adapter_limits.max_storage_buffer_binding_size as u64,
            offset_align: lim.min_storage_buffer_offset_alignment as u64,
            uniform_align: lim.min_uniform_buffer_offset_alignment as u64,
            max_buffer: adapter_limits.max_buffer_size,
            #[cfg(test)]
            test_cfa_group_cap: None,
            #[cfg(test)]
            test_fail_shared_upload: None,
            device,
            queue,
            debayer_bgl,
            warp_bgl,
            drizzle_bgl,
            debayer_pipeline,
            warp_pipeline,
            stack_pipeline,
            drizzle_pipeline,
            drizzle_stack_pipeline,
        })
    }

    pub fn label(&self) -> String {
        format!("wgpu {} ({})", self.backend_name, self.adapter_name)
    }

    pub(crate) fn supports_shared_cfa(&self) -> bool {
        self.device.features().contains(wgpu::Features::MAPPABLE_PRIMARY_BUFFERS)
    }

    /// Stack the kept frames in horizontal output strips on the GPU. For each strip only the
    /// source rows each frame maps onto it (plus a margin) are uploaded, in groups that fit
    /// one buffer, so GPU memory use does not grow with the number of frames.
    #[allow(clippy::too_many_arguments)]
    pub fn stack_all_strips(
        &self,
        frames: &crate::framestore::FrameStore,
        src_w: usize,
        src_h: usize,
        bayer: BayerPattern,
        interp: Interp,
        canvas: Canvas,
        homographies: &[Homography],
        scales: &[[f32; 3]],
        offsets: &[[f32; 3]],
        weights: &[[f32; 4]],
        sigma_low: f32,
        sigma_high: f32,
        feather_px: f32,
        log: &mut impl FnMut(&str),
    ) -> Result<(Vec<f32>, Vec<f32>, Vec<f32>)> {
        self.stack_with_upload(
            frames, src_w, src_h, bayer, interp, canvas, homographies, scales, offsets,
            weights, sigma_low, sigma_high, feather_px, !force_staged_cfa(), log,
        )
    }

    #[allow(clippy::too_many_arguments)]
    pub(crate) fn stack_with_upload(
        &self,
        frames: &crate::framestore::FrameStore,
        src_w: usize,
        src_h: usize,
        bayer: BayerPattern,
        interp: Interp,
        canvas: Canvas,
        homographies: &[Homography],
        scales: &[[f32; 3]],
        offsets: &[[f32; 3]],
        weights: &[[f32; 4]],
        sigma_low: f32,
        sigma_high: f32,
        feather_px: f32,
        request_shared: bool,
        log: &mut impl FnMut(&str),
    ) -> Result<(Vec<f32>, Vec<f32>, Vec<f32>)> {
        let run = |shared, log: &mut _| {
            // Capture validation/allocation errors before returning any output.
            self.device.push_error_scope(wgpu::ErrorFilter::OutOfMemory);
            self.device.push_error_scope(wgpu::ErrorFilter::Validation);
            let result = self.stack_strips_inner(
                frames, src_w, src_h, bayer, interp, canvas, homographies, scales, offsets,
                weights, sigma_low, sigma_high, feather_px, shared, log,
            );
            let validation = pollster::block_on(self.device.pop_error_scope());
            let oom = pollster::block_on(self.device.pop_error_scope());
            if matches!(result, Err(StripError::Fatal(_))) {
                return result;
            }
            if let Some(e) = oom {
                return Err(StripError::retry(format!("GPU out of memory while stacking: {e}")));
            }
            if let Some(e) = validation {
                return Err(StripError::retry(format!("GPU error while stacking: {e}")));
            }
            result
        };
        if request_shared && self.supports_shared_cfa() {
            match run(true, log) {
                Ok(output) => return Ok(output),
                Err(StripError::Fatal(e)) => return Err(e),
                Err(StripError::RetryStaged(e)) => {
                    // Finish submitted work and release resources from the first attempt
                    // before allocating the staged buffers and restarting the strips.
                    self.device.poll(wgpu::Maintain::Wait);
                    log(&format!("stack: shared CFA upload failed ({e}); retrying with staged uploads"));
                }
            }
        }
        run(false, log).map_err(|e| match e {
            StripError::Fatal(error) | StripError::RetryStaged(error) => error,
        })
    }

    #[allow(clippy::too_many_arguments)]
    fn stack_strips_inner(
        &self,
        frames: &crate::framestore::FrameStore,
        src_w: usize,
        src_h: usize,
        bayer: BayerPattern,
        interp: Interp,
        canvas: Canvas,
        homographies: &[Homography],
        scales: &[[f32; 3]],
        offsets: &[[f32; 3]],
        weights: &[[f32; 4]],
        sigma_low: f32,
        sigma_high: f32,
        feather_px: f32,
        shared_cfa: bool,
        log: &mut impl FnMut(&str),
    ) -> StripResult<(Vec<f32>, Vec<f32>, Vec<f32>)> {
        let n_frames = frames.len();
        let out_w = canvas.width;
        let out_h = canvas.height;
        let npix_total = out_w * out_h;

        // strip_all_buf holds f16-packed RGB+valid (8 B/px) in 32-pixel SIMDgroup tiles:
        // half the memory of vec4<f32>, so strips are twice as tall and debayer overlap drops.
        let max_strip_bytes = (1usize << 30)
            .min(self.max_storage_binding as usize / 2)
            .min(self.max_buffer as usize);
        let bytes_per_row = (n_frames * out_w * 8).max(1);
        let strip_h_max = (max_strip_bytes / bytes_per_row).clamp(1, 256).min(out_h);

        let max_strip_pix = strip_h_max * out_w;
        let max_tiles = max_strip_pix.div_ceil(32);
        let strip_all_bytes = (max_tiles * 32 * n_frames * 8) as u64;
        let strip_all_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("strip_all_f16_tiled"),
            size: strip_all_bytes,
            usage: wgpu::BufferUsages::STORAGE,
            mapped_at_creation: false,
        });

        let cfa_cap: u64 = (1024u64 << 20).min(self.max_buffer).min(self.max_storage_binding);
        #[cfg(test)]
        let cfa_cap = cfa_cap.min(self.test_cfa_group_cap.unwrap_or(cfa_cap));

        let weights_buf = self
            .device
            .create_buffer_init(&wgpu::util::BufferInitDescriptor {
                label: Some("weights"),
                contents: bytemuck::cast_slice(weights),
                usage: wgpu::BufferUsages::STORAGE,
            });

        let out_r_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("out_r"),
            size: (max_strip_pix * 4) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_SRC,
            mapped_at_creation: false,
        });
        let out_g_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("out_g"),
            size: (max_strip_pix * 4) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_SRC,
            mapped_at_creation: false,
        });
        let out_b_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("out_b"),
            size: (max_strip_pix * 4) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_SRC,
            mapped_at_creation: false,
        });

        let stage_r = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("stage_r_0"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("stage_r_1"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
        ];
        let stage_g = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("stage_g_0"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("stage_g_1"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
        ];
        let stage_b = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("stage_b_0"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("stage_b_1"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
        ];

        let stack_bgl = self.stack_pipeline.get_bind_group_layout(0);
        let sp_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("sp"),
            size: std::mem::size_of::<StackParams>() as u64,
            usage: wgpu::BufferUsages::UNIFORM | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });
        let stack_bg = self.device.create_bind_group(&wgpu::BindGroupDescriptor {
            label: Some("stack_bg"),
            layout: &stack_bgl,
            entries: &[
                wgpu::BindGroupEntry { binding: 0, resource: strip_all_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 1, resource: weights_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 2, resource: out_r_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 3, resource: out_g_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 4, resource: out_b_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 5, resource: sp_buf.as_entire_binding() },
            ],
        });

        let mut out_r = vec![0.0f32; npix_total];
        let mut out_g = vec![0.0f32; npix_total];
        let mut out_b = vec![0.0f32; npix_total];

        // Precompute strip geometry and CFA upload groups so strip s+1's first group
        // can be read/calibrated/packed on the CPU while the GPU executes strip s.
        struct StripGroup {
            frames: Vec<(usize, u64, u64)>, // (frame, byte_offset, byte_len)
            used: u64,
        }
        struct StripPlan {
            y0: usize,
            strip_h: usize,
            bands: Vec<(usize, usize)>,
            windows: Vec<(usize, usize)>,
            groups: Vec<StripGroup>,
        }

        // Each frame's CFA slice starts on a 4-byte (u32 word) boundary inside cfa_buf.
        let align = self.offset_align.max(4);
        let mut plans: Vec<StripPlan> = Vec::new();
        let mut max_bh_all = 0usize;
        let mut y0 = 0usize;
        while y0 < out_h {
            let strip_h = strip_h_max.min(out_h - y0);
            let bands: Vec<(usize, usize)> = homographies
                .iter()
                .map(|h| {
                    let b = source_band_for_strip(src_h, canvas, y0, strip_h, h);
                    if b.1 > max_bh_all {
                        max_bh_all = b.1;
                    }
                    b
                })
                .collect();
            let windows: Vec<(usize, usize)> = bands
                .iter()
                .map(|&(by0, bh)| {
                    let lo = by0.saturating_sub(CFA_MARGIN);
                    let hi = (by0 + bh + CFA_MARGIN).min(src_h);
                    (lo, hi - lo)
                })
                .collect();

            let mut groups = Vec::new();
            let mut f0 = 0usize;
            while f0 < n_frames {
                let mut gframes = Vec::new();
                let mut used: u64 = 0;
                let mut f = f0;
                while f < n_frames {
                    let nb = ((src_w * windows[f].1 * 2) as u64).div_ceil(4) * 4;
                    let start = used.div_ceil(align) * align;
                    if !gframes.is_empty() && start + nb > cfa_cap {
                        break;
                    }
                    gframes.push((f, start, nb));
                    used = start + nb;
                    f += 1;
                }
                groups.push(StripGroup {
                    frames: gframes,
                    used,
                });
                f0 = f;
            }

            plans.push(StripPlan {
                y0,
                strip_h,
                bands,
                windows,
                groups,
            });
            y0 += strip_h;
        }

        let band_cap_rows = max_bh_all.max(1).min(src_h);
        let rgb_stride = src_w * band_cap_rows;
        let rgb_batch_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("rgb_batch_f16"),
            size: (BATCH_FRAMES * rgb_stride * 8) as u64,
            usage: wgpu::BufferUsages::STORAGE,
            mapped_at_creation: false,
        });

        // Reusable per-group parameter buffers (1 storage buffer for all frames + 1 dynamic uniform buffer)
        let dp_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("debayer_params_all"),
            size: (n_frames * std::mem::size_of::<DebayerParams>()) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });
        let wp_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("warp_params_all"),
            size: (n_frames * std::mem::size_of::<WarpParams>()) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });
        let u_stride = self.uniform_align.max(std::mem::size_of::<BatchUniform>() as u64);
        let max_batches = n_frames.div_ceil(BATCH_FRAMES).max(1);
        let bu_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("batch_uniforms"),
            size: (max_batches as u64) * u_stride,
            usage: wgpu::BufferUsages::UNIFORM | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });

        let warp_bg = self.device.create_bind_group(&wgpu::BindGroupDescriptor {
            label: Some("warp_bg"),
            layout: &self.warp_bgl,
            entries: &[
                wgpu::BindGroupEntry { binding: 0, resource: rgb_batch_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 1, resource: strip_all_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 2, resource: wp_buf.as_entire_binding() },
                wgpu::BindGroupEntry {
                    binding: 3,
                    resource: wgpu::BindingResource::Buffer(wgpu::BufferBinding {
                        buffer: &bu_buf,
                        offset: 0,
                        size: std::num::NonZeroU64::new(std::mem::size_of::<BatchUniform>() as u64),
                    }),
                },
            ],
        });

        let fill_cfa = |group: &StripGroup, windows: &[(usize, usize)], bytes: &mut [u8]| -> Result<()> {
            let mut slices: Vec<(usize, usize, usize, &mut [u8])> =
                Vec::with_capacity(group.frames.len());
            let mut rest = bytes;
            let mut cursor = 0usize;
            for &(fi, start, nb) in &group.frames {
                let s = start as usize;
                let len = nb as usize;
                let skip = s - cursor;
                let (_, after_pad) = rest.split_at_mut(skip);
                let (dst, tail) = after_pad.split_at_mut(len);
                slices.push((fi, windows[fi].0, windows[fi].1, dst));
                rest = tail;
                cursor = s + len;
            }
            slices
                .into_par_iter()
                .try_for_each(|(fi, wy0, wrows, dst)| -> Result<()> {
                    let byte_len = src_w * wrows * 2;
                    let u16_dst: &mut [u16] = bytemuck::cast_slice_mut(&mut dst[..byte_len]);
                    frames.read_rows_into(fi, wy0, wrows, u16_dst)
                })
        };

        let group_count: usize = plans.iter().map(|plan| plan.groups.len()).sum();
        let upload = if shared_cfa { "shared" } else { "staged" };
        log(&format!("stack: {upload} CFA uploads ({group_count} groups across {} strips)", plans.len()));
        #[cfg(test)]
        let upload_count = std::cell::Cell::new(0usize);
        let upload_group_direct = |group: &StripGroup,
                                   windows: &[(usize, usize)],
                                   cfa_dst: &wgpu::Buffer|
         -> StripResult<()> {
            let Some(size) = std::num::NonZeroU64::new(group.used) else {
                return Ok(());
            };
            if !shared_cfa {
                let mut view = self.queue.write_buffer_with(cfa_dst, 0, size)
                    .ok_or_else(|| StageError::new("wgpu write_buffer_with failed"))?;
                return fill_cfa(group, windows, &mut view).map_err(StripError::Fatal);
            }

            #[cfg(test)]
            {
                upload_count.set(upload_count.get() + 1);
                if self.test_fail_shared_upload == Some(upload_count.get()) {
                    return Err(StripError::retry("injected shared upload failure"));
                }
            }
            // Mapping waits for the last submission that read this slot. Poll
            // without waiting for newer submissions so the other slot can stay busy.
            let slice = cfa_dst.slice(..size.get());
            let (tx, rx) = std::sync::mpsc::channel();
            slice.map_async(wgpu::MapMode::Write, move |result| {
                let _ = tx.send(result);
            });
            loop {
                self.device.poll(wgpu::Maintain::Poll);
                match rx.try_recv() {
                    Ok(result) => {
                        result.map_err(|e| StripError::retry(format!("shared CFA map failed: {e}")))?;
                        break;
                    }
                    Err(std::sync::mpsc::TryRecvError::Empty) => std::thread::yield_now(),
                    Err(std::sync::mpsc::TryRecvError::Disconnected) => {
                        return Err(StripError::retry("shared CFA map callback disconnected"));
                    }
                }
            }
            let result = {
                let mut view = slice.get_mapped_range_mut();
                fill_cfa(group, windows, &mut view)
            };
            cfa_dst.unmap();
            result.map_err(StripError::Fatal)
        };

        let max_cfa_used = plans
            .iter()
            .flat_map(|p| p.groups.iter())
            .map(|g| g.used)
            .max()
            .unwrap_or(4)
            .max(4);
        let cfa_usage = wgpu::BufferUsages::STORAGE | if shared_cfa {
            wgpu::BufferUsages::MAP_WRITE
        } else {
            wgpu::BufferUsages::COPY_DST
        };
        let cfa_bufs = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("cfa_windows_0"),
                size: max_cfa_used,
                usage: cfa_usage,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("cfa_windows_1"),
                size: max_cfa_used,
                usage: cfa_usage,
                mapped_at_creation: false,
            }),
        ];
        let make_debayer_bg = |buf: &wgpu::Buffer, label: &'static str| {
            self.device.create_bind_group(&wgpu::BindGroupDescriptor {
                label: Some(label),
                layout: &self.debayer_bgl,
                entries: &[
                    wgpu::BindGroupEntry { binding: 0, resource: buf.as_entire_binding() },
                    wgpu::BindGroupEntry { binding: 1, resource: rgb_batch_buf.as_entire_binding() },
                    wgpu::BindGroupEntry { binding: 2, resource: dp_buf.as_entire_binding() },
                    wgpu::BindGroupEntry {
                        binding: 3,
                        resource: wgpu::BindingResource::Buffer(wgpu::BufferBinding {
                            buffer: &bu_buf,
                            offset: 0,
                            size: std::num::NonZeroU64::new(
                                std::mem::size_of::<BatchUniform>() as u64,
                            ),
                        }),
                    },
                ],
            })
        };
        let debayer_bgs = [
            make_debayer_bg(&cfa_bufs[0], "debayer_bg_0"),
            make_debayer_bg(&cfa_bufs[1], "debayer_bg_1"),
        ];

        let mut dp_cpu: Vec<DebayerParams> = Vec::with_capacity(n_frames);
        let mut wp_cpu: Vec<WarpParams> = Vec::with_capacity(n_frames);
        let mut bu_cpu: Vec<u8> = vec![0u8; max_batches * (u_stride as usize)];

        if let Some(first_plan) = plans.first() {
            if let Some(first_group) = first_plan.groups.first() {
                crate::profile::time(&crate::profile::ST_FILL, || upload_group_direct(first_group, &first_plan.windows, &cfa_bufs[0]))?;
            }
        }

        type PendingReadback = (
            usize, // slot (0 or 1)
            usize, // strip_y0
            usize, // n_pixels
            u64,   // copy_bytes
            std::sync::mpsc::Receiver<std::result::Result<(), wgpu::BufferAsyncError>>,
            std::sync::mpsc::Receiver<std::result::Result<(), wgpu::BufferAsyncError>>,
            std::sync::mpsc::Receiver<std::result::Result<(), wgpu::BufferAsyncError>>,
        );
        let mut pending: Option<PendingReadback> = None;

        let finish_pending = |pending: &mut Option<PendingReadback>,
                              out_r: &mut [f32],
                              out_g: &mut [f32],
                              out_b: &mut [f32],
                              blocking: bool|
         -> Result<()> {
            if let Some((slot, p_y0, p_npix, p_bytes, rx_r, rx_g, rx_b)) = pending.take() {
                if blocking {
                    self.device.poll(wgpu::Maintain::Wait);
                }
                let wait_one = |rx: std::sync::mpsc::Receiver<
                    std::result::Result<(), wgpu::BufferAsyncError>,
                >|
                 -> Result<()> {
                    loop {
                        match rx.try_recv() {
                            Ok(res) => {
                                return res.map_err(|e| {
                                    StageError::new(format!("wgpu map failed: {e:?}"))
                                });
                            }
                            Err(std::sync::mpsc::TryRecvError::Empty) => {
                                self.device.poll(wgpu::Maintain::Poll);
                                std::thread::yield_now();
                            }
                            Err(std::sync::mpsc::TryRecvError::Disconnected) => {
                                return Err(StageError::new("wgpu map recv disconnected"));
                            }
                        }
                    }
                };
                wait_one(rx_r)?;
                wait_one(rx_g)?;
                wait_one(rx_b)?;
                let off = p_y0 * out_w;
                {
                    let view = stage_r[slot].slice(0..p_bytes).get_mapped_range();
                    out_r[off..off + p_npix].copy_from_slice(bytemuck::cast_slice(&view));
                }
                {
                    let view = stage_g[slot].slice(0..p_bytes).get_mapped_range();
                    out_g[off..off + p_npix].copy_from_slice(bytemuck::cast_slice(&view));
                }
                {
                    let view = stage_b[slot].slice(0..p_bytes).get_mapped_range();
                    out_b[off..off + p_npix].copy_from_slice(bytemuck::cast_slice(&view));
                }
                stage_r[slot].unmap();
                stage_g[slot].unmap();
                stage_b[slot].unmap();
            }
            Ok(())
        };

        // Shared buffers rotate per group. A strip can contain more than one
        // group, so the first slot of the next strip depends on that count.
        let mut shared_slot = 0;
        for s_idx in 0..plans.len() {
            let plan = &plans[s_idx];
            let strip_y0 = plan.y0;
            let strip_h = plan.strip_h;
            let n_pixels = strip_h * out_w;

            for (g_idx, group) in plan.groups.iter().enumerate() {
                let cfa_slot = if shared_cfa { shared_slot } else { s_idx & 1 };
                if g_idx > 0 {
                    crate::profile::time(&crate::profile::ST_FILL, || upload_group_direct(group, &plan.windows, &cfa_bufs[cfa_slot]))?;
                }
                let d_bg = &debayer_bgs[cfa_slot];

                dp_cpu.clear();
                wp_cpu.clear();
                for &(f, start, _nb) in &group.frames {
                    let (band_y0, band_h) = plan.bands[f];
                    dp_cpu.push(DebayerParams {
                        src_w: src_w as u32,
                        src_h: src_h as u32,
                        band_y0: band_y0 as u32,
                        band_h: band_h as u32,
                        bayer: bayer.as_u32(),
                        cfa_y0: plan.windows[f].0 as u32,
                        cfa_h: plan.windows[f].1 as u32,
                        cfa_word_offset: (start / 4) as u32,
                    });
                    let h = &homographies[f].m;
                    wp_cpu.push(WarpParams {
                        src_w: src_w as u32,
                        src_h: src_h as u32,
                        band_y0: band_y0 as u32,
                        band_h: band_h as u32,
                        out_w: out_w as u32,
                        strip_h: strip_h as u32,
                        y0: strip_y0 as u32,
                        interp: interp as u32,
                        ox: canvas.ox,
                        oy: canvas.oy,
                        frame_idx: f as u32,
                        n_frames: n_frames as u32,
                        h00: h[0] as f32, h01: h[1] as f32, h02: h[2] as f32, _p1: 0.0,
                        h10: h[3] as f32, h11: h[4] as f32, h12: h[5] as f32, _p2: 0.0,
                        h20: h[6] as f32, h21: h[7] as f32, h22: h[8] as f32, _p3: 0.0,
                        scale_r: scales[f][0], scale_g: scales[f][1], scale_b: scales[f][2], _p4: 0.0,
                        offset_r: offsets[f][0], offset_g: offsets[f][1], offset_b: offsets[f][2], feather_px,
                    });
                }
                self.queue.write_buffer(&dp_buf, 0, bytemuck::cast_slice(&dp_cpu));
                self.queue.write_buffer(&wp_buf, 0, bytemuck::cast_slice(&wp_cpu));

                let g_len = group.frames.len();
                let n_batches = g_len.div_ceil(BATCH_FRAMES);
                let mut batch_max_bh: Vec<(u32, u32)> = Vec::with_capacity(n_batches);
                for b_idx in 0..n_batches {
                    let b_start = b_idx * BATCH_FRAMES;
                    let b_len = (g_len - b_start).min(BATCH_FRAMES);
                    let max_bh = dp_cpu[b_start..b_start + b_len]
                        .iter()
                        .map(|d| d.band_h)
                        .max()
                        .unwrap_or(1);
                    let bu = BatchUniform {
                        batch_start: b_start as u32,
                        batch_len: b_len as u32,
                        rgb_stride: rgb_stride as u32,
                        _pad: 0,
                    };
                    let off = b_idx * (u_stride as usize);
                    let bytes = bytemuck::bytes_of(&bu);
                    bu_cpu[off..off + bytes.len()].copy_from_slice(bytes);
                    batch_max_bh.push((b_len as u32, max_bh));
                }
                self.queue
                    .write_buffer(&bu_buf, 0, &bu_cpu[..n_batches * (u_stride as usize)]);

                let mut encoder = self
                    .device
                    .create_command_encoder(&wgpu::CommandEncoderDescriptor {
                        label: Some("strip_frames"),
                    });
                {
                    let mut pass = encoder.begin_compute_pass(&wgpu::ComputePassDescriptor {
                        label: Some("strip_frames_pass"),
                        timestamp_writes: None,
                    });
                    for (b_idx, &(b_len, max_bh)) in batch_max_bh.iter().enumerate() {
                        let dyn_off = (b_idx as u32) * (u_stride as u32);
                        pass.set_pipeline(&self.debayer_pipeline);
                        pass.set_bind_group(0, d_bg, &[dyn_off]);
                        pass.dispatch_workgroups(
                            (src_w as u32).div_ceil(16),
                            max_bh.div_ceil(16),
                            b_len,
                        );
                        pass.set_pipeline(&self.warp_pipeline);
                        pass.set_bind_group(0, &warp_bg, &[dyn_off]);
                        pass.dispatch_workgroups(
                            (out_w as u32).div_ceil(32),
                            (strip_h as u32).div_ceil(8),
                            b_len,
                        );
                    }
                }
                self.queue.submit(Some(encoder.finish()));
                shared_slot ^= 1;
            }

            let sp = StackParams {
                n_frames: n_frames as u32,
                n_pixels: n_pixels as u32,
                sigma_low,
                sigma_high,
                max_iters: 10,
                _pad0: 0,
                _pad1: 0,
                _pad2: 0,
            };
            self.queue.write_buffer(&sp_buf, 0, bytemuck::bytes_of(&sp));

            let mut encoder = self
                .device
                .create_command_encoder(&wgpu::CommandEncoderDescriptor {
                    label: Some("strip_stack"),
                });
            {
                let mut pass = encoder.begin_compute_pass(&wgpu::ComputePassDescriptor {
                    label: Some("winsorized_pass"),
                    timestamp_writes: None,
                });
                pass.set_pipeline(&self.stack_pipeline);
                pass.set_bind_group(0, &stack_bg, &[]);
                pass.dispatch_workgroups((n_pixels as u32).div_ceil(256), 1, 1);
            }

            let slot = s_idx & 1;
            let copy_bytes = (n_pixels * 4) as u64;
            encoder.copy_buffer_to_buffer(&out_r_buf, 0, &stage_r[slot], 0, copy_bytes);
            encoder.copy_buffer_to_buffer(&out_g_buf, 0, &stage_g[slot], 0, copy_bytes);
            encoder.copy_buffer_to_buffer(&out_b_buf, 0, &stage_b[slot], 0, copy_bytes);

            self.queue.submit(Some(encoder.finish()));

            // Prefetch next strip's first group on CPU while current strip runs on GPU,
            // then drain only the PREVIOUS strip's readback without blocking on current strip.
            self.device.poll(wgpu::Maintain::Poll);
            if let Some(next_plan) = plans.get(s_idx + 1) {
                if let Some(next_group) = next_plan.groups.first() {
                    let cfa_slot = if shared_cfa { shared_slot } else { (s_idx + 1) & 1 };
                    crate::profile::time(&crate::profile::ST_FILL, || upload_group_direct(next_group, &next_plan.windows, &cfa_bufs[cfa_slot]))?;
                }
            }
            crate::profile::time(&crate::profile::ST_WAIT, || finish_pending(&mut pending, &mut out_r, &mut out_g, &mut out_b, false))?;

            let (tx_r, rx_r) = std::sync::mpsc::channel();
            let (tx_g, rx_g) = std::sync::mpsc::channel();
            let (tx_b, rx_b) = std::sync::mpsc::channel();
            stage_r[slot].slice(0..copy_bytes).map_async(wgpu::MapMode::Read, move |res| {
                let _ = tx_r.send(res);
            });
            stage_g[slot].slice(0..copy_bytes).map_async(wgpu::MapMode::Read, move |res| {
                let _ = tx_g.send(res);
            });
            stage_b[slot].slice(0..copy_bytes).map_async(wgpu::MapMode::Read, move |res| {
                let _ = tx_b.send(res);
            });
            pending = Some((slot, strip_y0, n_pixels, copy_bytes, rx_r, rx_g, rx_b));
        }
        crate::profile::time(&crate::profile::ST_WAIT, || finish_pending(&mut pending, &mut out_r, &mut out_g, &mut out_b, true))?;

        Ok((out_r, out_g, out_b))
    }

    /// CFA Bayer Drizzle stacking on the GPU (skips debayering, drops raw Bayer sensels directly
    /// onto a `scale`-upsampled canvas with `pixfrac` drop shrink and per-channel Winsorized
    /// sigma clipping).
    #[allow(clippy::too_many_arguments)]
    pub fn stack_all_strips_drizzle(
        &self,
        frames: &crate::framestore::FrameStore,
        src_w: usize,
        src_h: usize,
        bayer: BayerPattern,
        scale: usize,
        pixfrac: f32,
        canvas: Canvas,
        homographies: &[Homography],
        scales: &[[f32; 3]],
        offsets: &[[f32; 3]],
        weights: &[[f32; 4]],
        sigma_low: f32,
        sigma_high: f32,
    ) -> Result<(Vec<f32>, Vec<f32>, Vec<f32>)> {
        self.device.push_error_scope(wgpu::ErrorFilter::OutOfMemory);
        self.device.push_error_scope(wgpu::ErrorFilter::Validation);
        let result = self.stack_strips_drizzle_inner(
            frames, src_w, src_h, bayer, scale, pixfrac, canvas, homographies, scales, offsets,
            weights, sigma_low, sigma_high,
        );
        let validation = pollster::block_on(self.device.pop_error_scope());
        let oom = pollster::block_on(self.device.pop_error_scope());
        if let Some(e) = oom {
            return Err(StageError::new(format!("GPU out of memory while drizzling: {e}")));
        }
        if let Some(e) = validation {
            return Err(StageError::new(format!("GPU error while drizzling: {e}")));
        }
        result
    }

    #[allow(clippy::too_many_arguments)]
    fn stack_strips_drizzle_inner(
        &self,
        frames: &crate::framestore::FrameStore,
        src_w: usize,
        src_h: usize,
        bayer: BayerPattern,
        scale: usize,
        pixfrac: f32,
        canvas: Canvas,
        homographies: &[Homography],
        scales: &[[f32; 3]],
        offsets: &[[f32; 3]],
        weights: &[[f32; 4]],
        sigma_low: f32,
        sigma_high: f32,
    ) -> Result<(Vec<f32>, Vec<f32>, Vec<f32>)> {
        let n_frames = frames.len();
        let out_w = canvas.width * scale;
        let out_h = canvas.height * scale;
        let npix_total = out_w * out_h;
        let inv_scale = 1.0_f32 / (scale as f32);

        // strip_drizzle_buf holds vec4<u32> (16 B/px: per-channel f16 val+weight) in 32-px tiles
        let max_strip_bytes = (1usize << 30)
            .min(self.max_storage_binding as usize / 2)
            .min(self.max_buffer as usize);
        let bytes_per_row = (n_frames * out_w * 16).max(1);
        let strip_h_max = (max_strip_bytes / bytes_per_row).clamp(1, 256).min(out_h);

        let max_strip_pix = strip_h_max * out_w;
        let max_tiles = max_strip_pix.div_ceil(32);
        let strip_drizzle_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("strip_drizzle_tiled"),
            size: (max_tiles * 32 * n_frames * 16) as u64,
            usage: wgpu::BufferUsages::STORAGE,
            mapped_at_creation: false,
        });

        let cfa_cap: u64 = (1024u64 << 20).min(self.max_buffer).min(self.max_storage_binding);

        let weights_buf = self
            .device
            .create_buffer_init(&wgpu::util::BufferInitDescriptor {
                label: Some("dz_weights"),
                contents: bytemuck::cast_slice(weights),
                usage: wgpu::BufferUsages::STORAGE,
            });

        let out_r_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("dz_out_r"),
            size: (max_strip_pix * 4) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_SRC,
            mapped_at_creation: false,
        });
        let out_g_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("dz_out_g"),
            size: (max_strip_pix * 4) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_SRC,
            mapped_at_creation: false,
        });
        let out_b_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("dz_out_b"),
            size: (max_strip_pix * 4) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_SRC,
            mapped_at_creation: false,
        });

        let stage_r = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_stage_r_0"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_stage_r_1"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
        ];
        let stage_g = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_stage_g_0"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_stage_g_1"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
        ];
        let stage_b = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_stage_b_0"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_stage_b_1"),
                size: (max_strip_pix * 4) as u64,
                usage: wgpu::BufferUsages::MAP_READ | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
        ];

        let stack_bgl = self.drizzle_stack_pipeline.get_bind_group_layout(0);
        let sp_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("dz_sp"),
            size: std::mem::size_of::<StackParams>() as u64,
            usage: wgpu::BufferUsages::UNIFORM | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });
        let stack_bg = self.device.create_bind_group(&wgpu::BindGroupDescriptor {
            label: Some("dz_stack_bg"),
            layout: &stack_bgl,
            entries: &[
                wgpu::BindGroupEntry { binding: 0, resource: strip_drizzle_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 1, resource: weights_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 2, resource: out_r_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 3, resource: out_g_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 4, resource: out_b_buf.as_entire_binding() },
                wgpu::BindGroupEntry { binding: 5, resource: sp_buf.as_entire_binding() },
            ],
        });

        let mut out_r = vec![0.0f32; npix_total];
        let mut out_g = vec![0.0f32; npix_total];
        let mut out_b = vec![0.0f32; npix_total];

        struct StripGroup {
            frames: Vec<(usize, u64, u64)>,
            used: u64,
        }
        struct StripPlan {
            y0: usize,
            strip_h: usize,
            windows: Vec<(usize, usize)>,
            groups: Vec<StripGroup>,
        }

        let align = self.offset_align.max(4);
        let mut plans: Vec<StripPlan> = Vec::new();
        let mut y0 = 0usize;
        while y0 < out_h {
            let strip_h = strip_h_max.min(out_h - y0);
            let windows: Vec<(usize, usize)> = homographies
                .iter()
                .map(|h| source_band_for_strip_scaled(src_h, canvas, scale, y0, strip_h, h))
                .collect();

            let mut groups = Vec::new();
            let mut f0 = 0usize;
            while f0 < n_frames {
                let mut gframes = Vec::new();
                let mut used: u64 = 0;
                let mut f = f0;
                while f < n_frames {
                    let nb = ((src_w * windows[f].1 * 2) as u64).div_ceil(4) * 4;
                    let start = used.div_ceil(align) * align;
                    if !gframes.is_empty() && start + nb > cfa_cap {
                        break;
                    }
                    gframes.push((f, start, nb));
                    used = start + nb;
                    f += 1;
                }
                groups.push(StripGroup { frames: gframes, used });
                f0 = f;
            }
            plans.push(StripPlan { y0, strip_h, windows, groups });
            y0 += strip_h;
        }

        let dzp_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("drizzle_params_all"),
            size: (n_frames * std::mem::size_of::<DrizzleParams>()) as u64,
            usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });
        let u_stride = self.uniform_align.max(std::mem::size_of::<BatchUniform>() as u64);
        let max_batches = n_frames.div_ceil(BATCH_FRAMES).max(1);
        let bu_buf = self.device.create_buffer(&wgpu::BufferDescriptor {
            label: Some("dz_batch_uniforms"),
            size: (max_batches as u64) * u_stride,
            usage: wgpu::BufferUsages::UNIFORM | wgpu::BufferUsages::COPY_DST,
            mapped_at_creation: false,
        });

        let upload_group_direct = |group: &StripGroup,
                                   windows: &[(usize, usize)],
                                   cfa_dst: &wgpu::Buffer|
         -> Result<()> {
            let Some(sz) = std::num::NonZeroU64::new(group.used) else {
                return Ok(());
            };
            let mut view = self
                .queue
                .write_buffer_with(cfa_dst, 0, sz)
                .ok_or_else(|| StageError::new("wgpu write_buffer_with failed"))?;
            let need = group.used as usize;
            let mut slices: Vec<(usize, usize, usize, &mut [u8])> =
                Vec::with_capacity(group.frames.len());
            let mut rest = &mut view[..need];
            let mut cursor = 0usize;
            for &(fi, start, nb) in &group.frames {
                let s = start as usize;
                let len = nb as usize;
                let skip = s - cursor;
                let (_, after_pad) = rest.split_at_mut(skip);
                let (dst, tail) = after_pad.split_at_mut(len);
                slices.push((fi, windows[fi].0, windows[fi].1, dst));
                rest = tail;
                cursor = s + len;
            }
            slices
                .into_par_iter()
                .try_for_each(|(fi, wy0, wrows, dst)| -> Result<()> {
                    let byte_len = src_w * wrows * 2;
                    let u16_dst: &mut [u16] = bytemuck::cast_slice_mut(&mut dst[..byte_len]);
                    frames.read_rows_into(fi, wy0, wrows, u16_dst)
                })
        };

        let max_cfa_used = plans
            .iter()
            .flat_map(|p| p.groups.iter())
            .map(|g| g.used)
            .max()
            .unwrap_or(4)
            .max(4);
        let cfa_bufs = [
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_cfa_windows_0"),
                size: max_cfa_used,
                usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
            self.device.create_buffer(&wgpu::BufferDescriptor {
                label: Some("dz_cfa_windows_1"),
                size: max_cfa_used,
                usage: wgpu::BufferUsages::STORAGE | wgpu::BufferUsages::COPY_DST,
                mapped_at_creation: false,
            }),
        ];
        let make_drizzle_bg = |buf: &wgpu::Buffer, label: &'static str| {
            self.device.create_bind_group(&wgpu::BindGroupDescriptor {
                label: Some(label),
                layout: &self.drizzle_bgl,
                entries: &[
                    wgpu::BindGroupEntry { binding: 0, resource: buf.as_entire_binding() },
                    wgpu::BindGroupEntry { binding: 1, resource: strip_drizzle_buf.as_entire_binding() },
                    wgpu::BindGroupEntry { binding: 2, resource: dzp_buf.as_entire_binding() },
                    wgpu::BindGroupEntry {
                        binding: 3,
                        resource: wgpu::BindingResource::Buffer(wgpu::BufferBinding {
                            buffer: &bu_buf,
                            offset: 0,
                            size: std::num::NonZeroU64::new(
                                std::mem::size_of::<BatchUniform>() as u64,
                            ),
                        }),
                    },
                ],
            })
        };
        let drizzle_bgs = [
            make_drizzle_bg(&cfa_bufs[0], "drizzle_bg_0"),
            make_drizzle_bg(&cfa_bufs[1], "drizzle_bg_1"),
        ];

        let mut dzp_cpu: Vec<DrizzleParams> = Vec::with_capacity(n_frames);
        let mut bu_cpu: Vec<u8> = vec![0u8; max_batches * (u_stride as usize)];

        if let Some(first_plan) = plans.first() {
            if let Some(first_group) = first_plan.groups.first() {
                crate::profile::time(&crate::profile::ST_FILL, || upload_group_direct(first_group, &first_plan.windows, &cfa_bufs[0]))?;
            }
        }

        type PendingReadback = (
            usize, // slot (0 or 1)
            usize, // strip_y0
            usize, // n_pixels
            u64,   // copy_bytes
            std::sync::mpsc::Receiver<std::result::Result<(), wgpu::BufferAsyncError>>,
            std::sync::mpsc::Receiver<std::result::Result<(), wgpu::BufferAsyncError>>,
            std::sync::mpsc::Receiver<std::result::Result<(), wgpu::BufferAsyncError>>,
        );
        let mut pending: Option<PendingReadback> = None;

        let finish_pending = |pending: &mut Option<PendingReadback>,
                              out_r: &mut [f32],
                              out_g: &mut [f32],
                              out_b: &mut [f32],
                              blocking: bool|
         -> Result<()> {
            if let Some((slot, p_y0, p_npix, p_bytes, rx_r, rx_g, rx_b)) = pending.take() {
                if blocking {
                    self.device.poll(wgpu::Maintain::Wait);
                }
                let wait_one = |rx: std::sync::mpsc::Receiver<
                    std::result::Result<(), wgpu::BufferAsyncError>,
                >|
                 -> Result<()> {
                    loop {
                        match rx.try_recv() {
                            Ok(res) => {
                                return res.map_err(|e| {
                                    StageError::new(format!("wgpu map failed: {e:?}"))
                                });
                            }
                            Err(std::sync::mpsc::TryRecvError::Empty) => {
                                self.device.poll(wgpu::Maintain::Poll);
                                std::thread::yield_now();
                            }
                            Err(std::sync::mpsc::TryRecvError::Disconnected) => {
                                return Err(StageError::new("wgpu map recv disconnected"));
                            }
                        }
                    }
                };
                wait_one(rx_r)?;
                wait_one(rx_g)?;
                wait_one(rx_b)?;
                let off = p_y0 * out_w;
                {
                    let view = stage_r[slot].slice(0..p_bytes).get_mapped_range();
                    out_r[off..off + p_npix].copy_from_slice(bytemuck::cast_slice(&view));
                }
                {
                    let view = stage_g[slot].slice(0..p_bytes).get_mapped_range();
                    out_g[off..off + p_npix].copy_from_slice(bytemuck::cast_slice(&view));
                }
                {
                    let view = stage_b[slot].slice(0..p_bytes).get_mapped_range();
                    out_b[off..off + p_npix].copy_from_slice(bytemuck::cast_slice(&view));
                }
                stage_r[slot].unmap();
                stage_g[slot].unmap();
                stage_b[slot].unmap();
            }
            Ok(())
        };

        for s_idx in 0..plans.len() {
            let plan = &plans[s_idx];
            let strip_y0 = plan.y0;
            let strip_h = plan.strip_h;
            let n_pixels = strip_h * out_w;

            let cfa_slot = s_idx & 1;
            for (g_idx, group) in plan.groups.iter().enumerate() {
                if g_idx > 0 {
                    crate::profile::time(&crate::profile::ST_FILL, || upload_group_direct(group, &plan.windows, &cfa_bufs[cfa_slot]))?;
                }
                let dz_bg = &drizzle_bgs[cfa_slot];

                dzp_cpu.clear();
                for &(f, start, _nb) in &group.frames {
                    let h = &homographies[f].m;
                    dzp_cpu.push(DrizzleParams {
                        src_w: src_w as u32,
                        src_h: src_h as u32,
                        cfa_y0: plan.windows[f].0 as u32,
                        cfa_h: plan.windows[f].1 as u32,
                        cfa_word_offset: (start / 4) as u32,
                        bayer: bayer.as_u32(),
                        out_w: out_w as u32,
                        strip_h: strip_h as u32,
                        y0: strip_y0 as u32,
                        frame_idx: f as u32,
                        n_frames: n_frames as u32,
                        _pad0: 0,
                        ox: canvas.ox,
                        oy: canvas.oy,
                        inv_scale,
                        pixfrac,
                        h00: h[0] as f32, h01: h[1] as f32, h02: h[2] as f32, _p1: 0.0,
                        h10: h[3] as f32, h11: h[4] as f32, h12: h[5] as f32, _p2: 0.0,
                        h20: h[6] as f32, h21: h[7] as f32, h22: h[8] as f32, _p3: 0.0,
                        scale_r: scales[f][0], scale_g: scales[f][1], scale_b: scales[f][2], _p4: 0.0,
                        offset_r: offsets[f][0], offset_g: offsets[f][1], offset_b: offsets[f][2], feather_px: 0.0,
                    });
                }
                self.queue.write_buffer(&dzp_buf, 0, bytemuck::cast_slice(&dzp_cpu));

                let g_len = group.frames.len();
                let n_batches = g_len.div_ceil(BATCH_FRAMES);
                let mut batch_lens = Vec::with_capacity(n_batches);
                for b_idx in 0..n_batches {
                    let b_start = b_idx * BATCH_FRAMES;
                    let b_len = (g_len - b_start).min(BATCH_FRAMES);
                    let bu = BatchUniform {
                        batch_start: b_start as u32,
                        batch_len: b_len as u32,
                        rgb_stride: 0,
                        _pad: 0,
                    };
                    let off = b_idx * (u_stride as usize);
                    let bytes = bytemuck::bytes_of(&bu);
                    bu_cpu[off..off + bytes.len()].copy_from_slice(bytes);
                    batch_lens.push(b_len as u32);
                }
                self.queue
                    .write_buffer(&bu_buf, 0, &bu_cpu[..n_batches * (u_stride as usize)]);

                let mut encoder = self
                    .device
                    .create_command_encoder(&wgpu::CommandEncoderDescriptor {
                        label: Some("drizzle_frames"),
                    });
                {
                    let mut pass = encoder.begin_compute_pass(&wgpu::ComputePassDescriptor {
                        label: Some("drizzle_frames_pass"),
                        timestamp_writes: None,
                    });
                    pass.set_pipeline(&self.drizzle_pipeline);
                    for (b_idx, &b_len) in batch_lens.iter().enumerate() {
                        let dyn_off = (b_idx as u32) * (u_stride as u32);
                        pass.set_bind_group(0, dz_bg, &[dyn_off]);
                        pass.dispatch_workgroups(
                            (out_w as u32).div_ceil(32),
                            (strip_h as u32).div_ceil(8),
                            b_len,
                        );
                    }
                }
                self.queue.submit(Some(encoder.finish()));
            }

            let sp = StackParams {
                n_frames: n_frames as u32,
                n_pixels: n_pixels as u32,
                sigma_low,
                sigma_high,
                max_iters: 10,
                _pad0: 0,
                _pad1: 0,
                _pad2: 0,
            };
            self.queue.write_buffer(&sp_buf, 0, bytemuck::bytes_of(&sp));

            let mut encoder = self
                .device
                .create_command_encoder(&wgpu::CommandEncoderDescriptor {
                    label: Some("drizzle_stack"),
                });
            {
                let mut pass = encoder.begin_compute_pass(&wgpu::ComputePassDescriptor {
                    label: Some("drizzle_winsorized_pass"),
                    timestamp_writes: None,
                });
                pass.set_pipeline(&self.drizzle_stack_pipeline);
                pass.set_bind_group(0, &stack_bg, &[]);
                pass.dispatch_workgroups((n_pixels as u32).div_ceil(256), 1, 1);
            }

            let slot = s_idx & 1;
            let copy_bytes = (n_pixels * 4) as u64;
            encoder.copy_buffer_to_buffer(&out_r_buf, 0, &stage_r[slot], 0, copy_bytes);
            encoder.copy_buffer_to_buffer(&out_g_buf, 0, &stage_g[slot], 0, copy_bytes);
            encoder.copy_buffer_to_buffer(&out_b_buf, 0, &stage_b[slot], 0, copy_bytes);
            self.queue.submit(Some(encoder.finish()));

            self.device.poll(wgpu::Maintain::Poll);
            if let Some(next_plan) = plans.get(s_idx + 1) {
                if let Some(next_group) = next_plan.groups.first() {
                    crate::profile::time(&crate::profile::ST_FILL, || upload_group_direct(next_group, &next_plan.windows, &cfa_bufs[(s_idx + 1) & 1]))?;
                }
            }
            crate::profile::time(&crate::profile::ST_WAIT, || finish_pending(&mut pending, &mut out_r, &mut out_g, &mut out_b, false))?;

            let (tx_r, rx_r) = std::sync::mpsc::channel();
            let (tx_g, rx_g) = std::sync::mpsc::channel();
            let (tx_b, rx_b) = std::sync::mpsc::channel();
            stage_r[slot].slice(0..copy_bytes).map_async(wgpu::MapMode::Read, move |res| { let _ = tx_r.send(res); });
            stage_g[slot].slice(0..copy_bytes).map_async(wgpu::MapMode::Read, move |res| { let _ = tx_g.send(res); });
            stage_b[slot].slice(0..copy_bytes).map_async(wgpu::MapMode::Read, move |res| { let _ = tx_b.send(res); });
            pending = Some((slot, strip_y0, n_pixels, copy_bytes, rx_r, rx_g, rx_b));
        }
        crate::profile::time(&crate::profile::ST_WAIT, || finish_pending(&mut pending, &mut out_r, &mut out_g, &mut out_b, true))?;

        Ok((out_r, out_g, out_b))
    }
}
