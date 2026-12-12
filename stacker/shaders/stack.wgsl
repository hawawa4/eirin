// Cross-platform WebGPU (WGSL) compute shaders for darkroom stacking:
//   1. rcd_debayer_batch:      Fused 2-pass RCD debayering in threadgroup shared memory
//                              (16x16 workgroup, 22x22 CFA + 18x18 green tile), batched in 3D,
//                              writing f16-packed RGB (8 B/px).
//   2. warp_rgb_batch:         Batched 3D clamped Catmull-Rom bicubic (or bilinear) homography
//                              warp + add+scale norm, writing f16-packed SIMDgroup-tiled AoSoA
//                              strip_all (8 B/px, 32-pixel tiles for L2-resident stacking).
//   3. winsorized_stack_strip: Weighted Winsorized sigma-clipped stacking in full 32-bit float
//                              over L2-cache-resident 32-pixel tiles.
//
// Uses standard WGSL `pack2x16float` / `unpack2x16float` (zero optional shader extensions across
// Metal on macOS, DirectX 12 on Windows, and Vulkan on Windows/Linux).

struct DebayerParams {
    src_w: u32,
    src_h: u32,
    band_y0: u32,
    band_h: u32,
    bayer: u32,           // 0=RGGB, 1=GRBG, 2=GBRG, 3=BGGR
    cfa_y0: u32,          // first frame row held in the frame's CFA slice
    cfa_h: u32,           // rows held in the frame's CFA slice
    cfa_word_offset: u32, // starting u32 word offset inside src_cfa_group
};

struct WarpParams {
    src_w: u32,
    src_h: u32,
    band_y0: u32,
    band_h: u32,
    out_w: u32,
    strip_h: u32,
    y0: u32,
    interp: u32, // 0=bilinear, 1=bicubic
    ox: i32,
    oy: i32,
    frame_idx: u32,
    n_frames: u32,
    // Inverse homography H: reference (rx, ry) -> source (sx, sy)
    h00: f32, h01: f32, h02: f32, _p1: f32,
    h10: f32, h11: f32, h12: f32, _p2: f32,
    h20: f32, h21: f32, h22: f32, _p3: f32,
    // Per-channel add+scale normalization: out_c = raw_c * scale_c + offset_c
    scale_r: f32, scale_g: f32, scale_b: f32, _p4: f32,
    offset_r: f32, offset_g: f32, offset_b: f32, feather_px: f32,
};

struct BatchUniform {
    batch_start: u32, // starting index in debayer_params / warp_params
    batch_len: u32,   // number of frames in this 3D batch (gid.z in 0..batch_len)
    rgb_stride: u32,  // pixels per batch slot inside rgb_batch
    _pad: u32,
};

struct StackParams {
    n_frames: u32,
    n_pixels: u32, // strip_h * out_w
    sigma_low: f32,
    sigma_high: f32,
    max_iters: u32,
    _pad0: u32,
    _pad1: u32,
    _pad2: u32,
};

fn cfa_color(x: i32, y: i32, bayer: u32) -> u32 {
    let px = u32(x) & 1u;
    let py = u32(y) & 1u;
    if (bayer == 0u) {
        if (py == 0u) { return select(1u, 0u, px == 0u); }
        return select(2u, 1u, px == 0u);
    }
    if (bayer == 1u) {
        if (py == 0u) { return select(0u, 1u, px == 0u); }
        return select(1u, 2u, px == 0u);
    }
    if (bayer == 2u) {
        if (py == 0u) { return select(2u, 1u, px == 0u); }
        return select(1u, 0u, px == 0u);
    }
    if (py == 0u) { return select(1u, 2u, px == 0u); }
    return select(0u, 1u, px == 0u);
}

// ---------- Kernel 1: Fused shared-memory RCD debayer (batched 3D) ----------

@group(0) @binding(0) var<storage, read> src_cfa_group: array<u32>;
@group(0) @binding(1) var<storage, read_write> rgb_batch_out: array<vec2<u32>>;
@group(0) @binding(2) var<storage, read> debayer_params: array<DebayerParams>;
@group(0) @binding(3) var<uniform> bu_d: BatchUniform;

// 16x16 workgroup -> 18x18 green halo (+/-1) -> 22x22 CFA halo (+/-3)
var<workgroup> tile_cfa: array<f32, 484>;   // 22 * 22
var<workgroup> tile_green: array<f32, 324>; // 18 * 18

fn load_cfa_global(dp: DebayerParams, x: i32, y: i32) -> f32 {
    let w = i32(dp.src_w);
    let h = i32(dp.src_h);
    let cx = clamp(x, 0, w - 1);
    let cy = clamp(y, 0, h - 1);
    let ly = clamp(cy - i32(dp.cfa_y0), 0, i32(dp.cfa_h) - 1);
    let idx = u32(ly * w + cx);
    let pair = unpack2x16float(src_cfa_group[dp.cfa_word_offset + (idx >> 1u)]);
    return select(pair.y, pair.x, (idx & 1u) == 0u);
}

fn compute_green_tile(dp: DebayerParams, wg_x: i32, y_base: i32, gx: i32, gy: i32) -> f32 {
    let x = wg_x + gx - 1;
    let y = y_base + gy - 1;
    let cx = gx + 2;
    let cy = gy + 2;
    let c = tile_cfa[u32(cy * 22 + cx)];
    if (cfa_color(x, y, dp.bayer) == 1u) {
        return c;
    }

    let n1 = tile_cfa[u32((cy - 1) * 22 + cx)];
    let s1 = tile_cfa[u32((cy + 1) * 22 + cx)];
    let w1 = tile_cfa[u32(cy * 22 + (cx - 1))];
    let e1 = tile_cfa[u32(cy * 22 + (cx + 1))];
    let n2 = tile_cfa[u32((cy - 2) * 22 + cx)];
    let s2 = tile_cfa[u32((cy + 2) * 22 + cx)];
    let w2 = tile_cfa[u32(cy * 22 + (cx - 2))];
    let e2 = tile_cfa[u32(cy * 22 + (cx + 2))];
    let nw = tile_cfa[u32((cy - 1) * 22 + (cx - 1))];
    let ne = tile_cfa[u32((cy - 1) * 22 + (cx + 1))];
    let sw = tile_cfa[u32((cy + 1) * 22 + (cx - 1))];
    let se = tile_cfa[u32((cy + 1) * 22 + (cx + 1))];

    let dv = (n1 - s1) * (n1 - s1)
           + (2.0 * c - n2 - s2) * (2.0 * c - n2 - s2) * 0.5
           + 0.5 * ((nw - sw) * (nw - sw) + (ne - se) * (ne - se));
    let dh = (w1 - e1) * (w1 - e1)
           + (2.0 * c - w2 - e2) * (2.0 * c - w2 - e2) * 0.5
           + 0.5 * ((nw - ne) * (nw - ne) + (sw - se) * (sw - se));

    let g_v = 0.5 * (n1 + s1) + 0.25 * (2.0 * c - n2 - s2);
    let g_h = 0.5 * (w1 + e1) + 0.25 * (2.0 * c - w2 - e2);

    let eps = 1e-6;
    let wv = 1.0 / (dv + eps);
    let wh = 1.0 / (dh + eps);
    let g = (wv * g_v + wh * g_h) / (wv + wh);

    let g_min = min(min(n1, s1), min(w1, e1));
    let g_max = max(max(n1, s1), max(w1, e1));
    return clamp(g, g_min * 0.5, max(g_max * 1.5, g_max + 1e-5));
}

@compute @workgroup_size(16, 16, 1)
fn rcd_debayer_batch(
    @builtin(global_invocation_id) gid: vec3<u32>,
    @builtin(local_invocation_id) lid: vec3<u32>,
    @builtin(workgroup_id) wg_id: vec3<u32>,
) {
    let batch_slot = wg_id.z;
    if (batch_slot >= bu_d.batch_len) {
        return;
    }
    let dp = debayer_params[bu_d.batch_start + batch_slot];
    let wg_x = i32(wg_id.x) * 16;
    let wg_y = i32(wg_id.y) * 16;
    let y_base = i32(dp.band_y0) + wg_y;

    // Cooperative load of 22x22 = 484 CFA pixels (2 loads per thread)
    let tid = lid.y * 16u + lid.x;
    for (var idx = tid; idx < 484u; idx = idx + 256u) {
        let cy = i32(idx / 22u);
        let cx = i32(idx % 22u);
        tile_cfa[idx] = load_cfa_global(dp, wg_x + cx - 3, y_base + cy - 3);
    }
    workgroupBarrier();

    // Cooperative Pass 1: 18x18 = 324 green pixels (1-2 pixels per thread)
    for (var idx = tid; idx < 324u; idx = idx + 256u) {
        let gy = i32(idx / 18u);
        let gx = i32(idx % 18u);
        tile_green[idx] = compute_green_tile(dp, wg_x, y_base, gx, gy);
    }
    workgroupBarrier();

    if (gid.x >= dp.src_w || gid.y >= dp.band_h) {
        return;
    }

    let x = i32(gid.x);
    let y = i32(dp.band_y0 + gid.y);
    let w = i32(dp.src_w);
    let bh = i32(dp.band_h);
    let lx = i32(lid.x);
    let ly = i32(lid.y);
    let tc_x = lx + 3;
    let tc_y = ly + 3;
    let tg_x = lx + 1;
    let tg_y = ly + 1;

    // Border-clamped local offsets match the 2-pass kernel's clamp(x, 0, w-1) / clamp(y-by0, 0, bh-1)
    let dx_w = select(-1, 0, x == 0);
    let dx_e = select(1, 0, x + 1 >= w);
    let dy_n = select(-1, 0, i32(gid.y) == 0);
    let dy_s = select(1, 0, i32(gid.y) + 1 >= bh);

    let g = tile_green[u32(tg_y * 18 + tg_x)];
    let c = tile_cfa[u32(tc_y * 22 + tc_x)];
    let col = cfa_color(x, y, dp.bayer);

    var r: f32;
    var b: f32;
    if (col == 0u || col == 2u) {
        let d_nw = tile_cfa[u32((tc_y - 1) * 22 + (tc_x - 1))] - tile_green[u32((tg_y + dy_n) * 18 + (tg_x + dx_w))];
        let d_ne = tile_cfa[u32((tc_y - 1) * 22 + (tc_x + 1))] - tile_green[u32((tg_y + dy_n) * 18 + (tg_x + dx_e))];
        let d_sw = tile_cfa[u32((tc_y + 1) * 22 + (tc_x - 1))] - tile_green[u32((tg_y + dy_s) * 18 + (tg_x + dx_w))];
        let d_se = tile_cfa[u32((tc_y + 1) * 22 + (tc_x + 1))] - tile_green[u32((tg_y + dy_s) * 18 + (tg_x + dx_e))];

        let d_p = (d_nw - d_se) * (d_nw - d_se);
        let d_q = (d_ne - d_sw) * (d_ne - d_sw);
        let eps = 1e-6;
        let wp = 1.0 / (d_p + eps);
        let wq = 1.0 / (d_q + eps);
        let opp_diff = (wp * 0.5 * (d_nw + d_se) + wq * 0.5 * (d_ne + d_sw)) / (wp + wq);
        let opp = max(0.0, g + opp_diff);

        if (col == 0u) {
            r = c;
            b = opp;
        } else {
            r = opp;
            b = c;
        }
    } else {
        let d_w = tile_cfa[u32(tc_y * 22 + (tc_x - 1))] - tile_green[u32(tg_y * 18 + (tg_x + dx_w))];
        let d_e = tile_cfa[u32(tc_y * 22 + (tc_x + 1))] - tile_green[u32(tg_y * 18 + (tg_x + dx_e))];
        let d_n = tile_cfa[u32((tc_y - 1) * 22 + tc_x)] - tile_green[u32((tg_y + dy_n) * 18 + tg_x)];
        let d_s = tile_cfa[u32((tc_y + 1) * 22 + tc_x)] - tile_green[u32((tg_y + dy_s) * 18 + tg_x)];

        let h_val = max(0.0, g + 0.5 * (d_w + d_e));
        let v_val = max(0.0, g + 0.5 * (d_n + d_s));
        let r_on_row = (cfa_color(x + 1, y, dp.bayer) == 0u);
        r = select(v_val, h_val, r_on_row);
        b = select(h_val, v_val, r_on_row);
    }

    let out_idx = batch_slot * bu_d.rgb_stride + gid.y * dp.src_w + gid.x;
    rgb_batch_out[out_idx] = vec2<u32>(
        pack2x16float(vec2<f32>(r, g)),
        pack2x16float(vec2<f32>(b, 1.0)),
    );
}

// ---------- Kernel 2: Batched 3D homography warp -> tiled f16 strip_all ----------

@group(0) @binding(0) var<storage, read> rgb_batch_in: array<vec2<u32>>;
@group(0) @binding(1) var<storage, read_write> strip_all_w: array<vec2<u32>>;
@group(0) @binding(2) var<storage, read> warp_params: array<WarpParams>;
@group(0) @binding(3) var<uniform> bu_w: BatchUniform;

fn catmull_rom_weights(t: f32) -> vec4<f32> {
    let t2 = t * t;
    let t3 = t2 * t;
    return vec4<f32>(
        -0.5 * t3 +       t2 - 0.5 * t,
         1.5 * t3 - 2.5 * t2 + 1.0,
        -1.5 * t3 + 2.0 * t2 + 0.5 * t,
         0.5 * t3 - 0.5 * t2
    );
}

fn sample_rgb_batch(slot_base: u32, x: i32, y: i32, w: i32, band_y0: i32, band_h: i32) -> vec3<f32> {
    let cx = clamp(x, 0, w - 1);
    let cy = clamp(y - band_y0, 0, band_h - 1);
    let p = rgb_batch_in[slot_base + u32(cy * w + cx)];
    let rg = unpack2x16float(p.x);
    let ba = unpack2x16float(p.y);
    return vec3<f32>(rg.x, rg.y, ba.x);
}

@compute @workgroup_size(32, 8, 1)
fn warp_rgb_batch(@builtin(global_invocation_id) gid: vec3<u32>) {
    let batch_slot = gid.z;
    if (batch_slot >= bu_w.batch_len) {
        return;
    }
    let wp = warp_params[bu_w.batch_start + batch_slot];
    if (gid.x >= wp.out_w || gid.y >= wp.strip_h) {
        return;
    }

    // SIMDgroup-tiled AoSoA layout: [tile_of_32_px][frame][lane_0..31]
    let pix = gid.y * wp.out_w + gid.x;
    let tile_id = pix >> 5u;
    let lane = pix & 31u;
    let out_idx = (tile_id * wp.n_frames + wp.frame_idx) * 32u + lane;

    let rx = f32(i32(gid.x) + wp.ox);
    let ry = f32(i32(wp.y0 + gid.y) + wp.oy);

    let denom = wp.h20 * rx + wp.h21 * ry + wp.h22;
    if (abs(denom) < 1e-8) {
        strip_all_w[out_idx] = vec2<u32>(0u, 0u);
        return;
    }
    let sx = (wp.h00 * rx + wp.h01 * ry + wp.h02) / denom;
    let sy = (wp.h10 * rx + wp.h11 * ry + wp.h12) / denom;

    let w = i32(wp.src_w);
    let h = i32(wp.src_h);
    if (sx < 0.0 || sy < 0.0 || sx > f32(w - 1) || sy > f32(h - 1)) {
        strip_all_w[out_idx] = vec2<u32>(0u, 0u);
        return;
    }

    let x0 = i32(floor(sx));
    let y0 = i32(floor(sy));
    let fx = sx - f32(x0);
    let fy = sy - f32(y0);
    let by0 = i32(wp.band_y0);
    let bh = i32(wp.band_h);
    let slot_base = batch_slot * bu_w.rgb_stride;

    var rgb: vec3<f32>;
    if (wp.interp == 0u) {
        let x1 = min(x0 + 1, w - 1);
        let y1 = min(y0 + 1, h - 1);
        let c00 = sample_rgb_batch(slot_base, x0, y0, w, by0, bh);
        let c10 = sample_rgb_batch(slot_base, x1, y0, w, by0, bh);
        let c01 = sample_rgb_batch(slot_base, x0, y1, w, by0, bh);
        let c11 = sample_rgb_batch(slot_base, x1, y1, w, by0, bh);
        rgb = mix(mix(c00, c10, fx), mix(c01, c11, fx), fy);
    } else {
        let wx = catmull_rom_weights(fx);
        let wy = catmull_rom_weights(fy);
        var acc = vec3<f32>(0.0);
        var c_min = vec3<f32>(1e30);
        var c_max = vec3<f32>(-1e30);
        for (var j: i32 = 0; j < 4; j = j + 1) {
            let sy_i = clamp(y0 + j - 1, 0, h - 1);
            var row_acc = vec3<f32>(0.0);
            for (var i: i32 = 0; i < 4; i = i + 1) {
                let sx_i = clamp(x0 + i - 1, 0, w - 1);
                let s = sample_rgb_batch(slot_base, sx_i, sy_i, w, by0, bh);
                if ((i == 1 || i == 2) && (j == 1 || j == 2)) {
                    c_min = min(c_min, s);
                    c_max = max(c_max, s);
                }
                row_acc = row_acc + s * wx[i];
            }
            acc = acc + row_acc * wy[j];
        }
        rgb = clamp(acc, c_min, max(c_max * 1.25, c_max));
    }

    rgb = vec3<f32>(
        rgb.x * wp.scale_r + wp.offset_r,
        rgb.y * wp.scale_g + wp.offset_g,
        rgb.z * wp.scale_b + wp.offset_b,
    );
    var fw: f32 = 1.0;
    if (wp.feather_px > 0.0) {
        let edge_d = min(min(sx, f32(w - 1) - sx), min(sy, f32(h - 1) - sy));
        let t = clamp(edge_d / wp.feather_px, 0.0, 1.0);
        fw = max(1e-3, t * t * (3.0 - 2.0 * t));
    }
    strip_all_w[out_idx] = vec2<u32>(
        pack2x16float(vec2<f32>(rgb.x, rgb.y)),
        pack2x16float(vec2<f32>(rgb.z, fw)),
    );
}

// ---------- Kernel 3: L2-resident Winsorized sigma-clipped stacking ----------

@group(0) @binding(0) var<storage, read> strip_all_s: array<vec2<u32>>;
// Per-frame weights of R, G, B (w unused, for 16-byte alignment).
@group(0) @binding(1) var<storage, read> weights_s: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read_write> out_r: array<f32>;
@group(0) @binding(3) var<storage, read_write> out_g: array<f32>;
@group(0) @binding(4) var<storage, read_write> out_b: array<f32>;
@group(0) @binding(5) var<uniform> sp: StackParams;

@compute @workgroup_size(256, 1, 1)
fn winsorized_stack_strip(@builtin(global_invocation_id) gid: vec3<u32>) {
    let pix = gid.x;
    if (pix >= sp.n_pixels) {
        return;
    }

    let tile_id = pix >> 5u;
    let lane = pix & 31u;
    let tile_base = tile_id * sp.n_frames * 32u + lane;

    var count: u32 = 0u;
    var v0 = vec3<f32>(0.0);
    var sum_d = vec3<f32>(0.0);
    var sum_d2 = vec3<f32>(0.0);
    for (var f: u32 = 0u; f < sp.n_frames; f = f + 1u) {
        let p = strip_all_s[tile_base + f * 32u];
        let ba = unpack2x16float(p.y);
        if (ba.y > 0.0) {
            let rg = unpack2x16float(p.x);
            let v = vec3<f32>(rg.x, rg.y, ba.x);
            if (count == 0u) {
                v0 = v;
            }
            let d = v - v0;
            sum_d = sum_d + d;
            sum_d2 = sum_d2 + d * d;
            count = count + 1u;
        }
    }
    if (count == 0u) {
        out_r[pix] = 0.0;
        out_g[pix] = 0.0;
        out_b[pix] = 0.0;
        return;
    }
    if (count <= 2u) {
        var wsum = vec3<f32>(0.0);
        var vsum = vec3<f32>(0.0);
        for (var f: u32 = 0u; f < sp.n_frames; f = f + 1u) {
            let p = strip_all_s[tile_base + f * 32u];
            let ba = unpack2x16float(p.y);
            if (ba.y > 0.0) {
                let rg = unpack2x16float(p.x);
                let w = weights_s[f].xyz * ba.y;
                vsum = vsum + vec3<f32>(rg.x, rg.y, ba.x) * w;
                wsum = wsum + w;
            }
        }
        let out_val = select(vec3<f32>(0.0), vsum / max(wsum, vec3<f32>(1e-30)), wsum > vec3<f32>(0.0));
        out_r[pix] = out_val.x;
        out_g[pix] = out_val.y;
        out_b[pix] = out_val.z;
        return;
    }

    let inv_n = 1.0 / f32(count);
    let mean_d = sum_d * inv_n;
    var center = v0 + mean_d;
    var sigma = sqrt(max((sum_d2 - sum_d * mean_d) * inv_n, vec3<f32>(0.0)));
    var done = (sigma < vec3<f32>(1e-7));

    for (var it: u32 = 0u; it < sp.max_iters; it = it + 1u) {
        if (all(done)) {
            break;
        }
        let lo = center - 1.5 * sigma;
        let hi = center + 1.5 * sigma;
        var w_sum = vec3<f32>(0.0);
        var w_sum2 = vec3<f32>(0.0);
        for (var f: u32 = 0u; f < sp.n_frames; f = f + 1u) {
            let p = strip_all_s[tile_base + f * 32u];
            let ba = unpack2x16float(p.y);
            if (ba.y > 0.0) {
                let rg = unpack2x16float(p.x);
                let vc = clamp(vec3<f32>(rg.x, rg.y, ba.x), lo, hi);
                let d = vc - center;
                w_sum = w_sum + d;
                w_sum2 = w_sum2 + d * d;
            }
        }
        let w_mean = w_sum * inv_n;
        let new_center = center + w_mean;
        let new_sigma = 1.134 * sqrt(max((w_sum2 - w_sum * w_mean) * inv_n, vec3<f32>(0.0)));
        let conv = abs(new_sigma - sigma) <= 1e-5 * max(sigma, vec3<f32>(1e-6));
        center = select(new_center, center, done);
        sigma = select(new_sigma, sigma, done);
        done = done | conv | (sigma < vec3<f32>(1e-7));
    }

    let lo_cut = center - sp.sigma_low * sigma;
    let hi_cut = center + sp.sigma_high * sigma;
    let flat = (sigma < vec3<f32>(1e-7));
    var wsum = vec3<f32>(0.0);
    var vsum = vec3<f32>(0.0);
    for (var f: u32 = 0u; f < sp.n_frames; f = f + 1u) {
        let p = strip_all_s[tile_base + f * 32u];
        let ba = unpack2x16float(p.y);
        if (ba.y > 0.0) {
            let rg = unpack2x16float(p.x);
            let v = vec3<f32>(rg.x, rg.y, ba.x);
            let keep = flat | ((v >= lo_cut) & (v <= hi_cut));
            let w = select(vec3<f32>(0.0), weights_s[f].xyz * ba.y, keep);
            vsum = vsum + v * w;
            wsum = wsum + w;
        }
    }
    let out_val = select(center, vsum / max(wsum, vec3<f32>(1e-30)), wsum > vec3<f32>(0.0));
    out_r[pix] = out_val.x;
    out_g[pix] = out_val.y;
    out_b[pix] = out_val.z;
}

// ---------- Kernel 4: Batched 3D CFA Bayer Drizzle (no debayering) ----------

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
    inv_scale: f32, // 1.0 / drizzle_scale (e.g. 0.5 for 2x drizzle)
    pixfrac: f32,   // drop shrink factor (0.1 .. 1.0)
    h00: f32, h01: f32, h02: f32, _p1: f32,
    h10: f32, h11: f32, h12: f32, _p2: f32,
    h20: f32, h21: f32, h22: f32, _p3: f32,
    scale_r: f32, scale_g: f32, scale_b: f32, _p4: f32,
    offset_r: f32, offset_g: f32, offset_b: f32, _p5: f32,
};

@group(0) @binding(0) var<storage, read> drizzle_cfa_group: array<u32>;
@group(0) @binding(1) var<storage, read_write> strip_drizzle_w: array<vec4<u32>>;
@group(0) @binding(2) var<storage, read> drizzle_params: array<DrizzleParams>;
@group(0) @binding(3) var<uniform> bu_dz: BatchUniform;

fn load_cfa_drizzle(dp: DrizzleParams, x: i32, y: i32) -> f32 {
    let w = i32(dp.src_w);
    let ly = clamp(y - i32(dp.cfa_y0), 0, i32(dp.cfa_h) - 1);
    let idx = u32(ly * w + x);
    let pair = unpack2x16float(drizzle_cfa_group[dp.cfa_word_offset + (idx >> 1u)]);
    return select(pair.y, pair.x, (idx & 1u) == 0u);
}

@compute @workgroup_size(32, 8, 1)
fn drizzle_cfa_batch(@builtin(global_invocation_id) gid: vec3<u32>) {
    let batch_slot = gid.z;
    if (batch_slot >= bu_dz.batch_len) {
        return;
    }
    let dp = drizzle_params[bu_dz.batch_start + batch_slot];
    if (gid.x >= dp.out_w || gid.y >= dp.strip_h) {
        return;
    }

    let pix = gid.y * dp.out_w + gid.x;
    let tile_id = pix >> 5u;
    let lane = pix & 31u;
    let out_idx = (tile_id * dp.n_frames + dp.frame_idx) * 32u + lane;

    let rx = f32(dp.ox) + (f32(gid.x) + 0.5) * dp.inv_scale - 0.5;
    let ry = f32(dp.oy) + (f32(dp.y0 + gid.y) + 0.5) * dp.inv_scale - 0.5;

    let denom = dp.h20 * rx + dp.h21 * ry + dp.h22;
    if (abs(denom) < 1e-8) {
        strip_drizzle_w[out_idx] = vec4<u32>(0u, 0u, 0u, 0u);
        return;
    }
    let sx = (dp.h00 * rx + dp.h01 * ry + dp.h02) / denom;
    let sy = (dp.h10 * rx + dp.h11 * ry + dp.h12) / denom;

    let w = i32(dp.src_w);
    let h = i32(dp.src_h);
    let h_out = 0.5 * dp.inv_scale;
    let h_drop = 0.5 * dp.pixfrac;
    let reach = h_out + h_drop;

    if (sx < -reach || sy < -reach || sx > f32(w - 1) + reach || sy > f32(h - 1) + reach) {
        strip_drizzle_w[out_idx] = vec4<u32>(0u, 0u, 0u, 0u);
        return;
    }

    let ix_min = max(0, i32(floor(sx - reach + 1.0)));
    let ix_max = min(w - 1, i32(floor(sx + reach)));
    let iy_min = max(0, i32(floor(sy - reach + 1.0)));
    let iy_max = min(h - 1, i32(floor(sy + reach)));

    var sum_v = vec3<f32>(0.0);
    var sum_w = vec3<f32>(0.0);

    for (var iy = iy_min; iy <= iy_max; iy = iy + 1) {
        let oy = min(sy + h_out, f32(iy) + h_drop) - max(sy - h_out, f32(iy) - h_drop);
        if (oy <= 0.0) {
            continue;
        }
        for (var ix = ix_min; ix <= ix_max; ix = ix + 1) {
            let ox = min(sx + h_out, f32(ix) + h_drop) - max(sx - h_out, f32(ix) - h_drop);
            if (ox <= 0.0) {
                continue;
            }
            let area = ox * oy;
            let raw = load_cfa_drizzle(dp, ix, iy);
            let col = cfa_color(ix, iy, dp.bayer);
            if (col == 0u) {
                let v = raw * dp.scale_r + dp.offset_r;
                sum_v.x = sum_v.x + v * area;
                sum_w.x = sum_w.x + area;
            } else if (col == 1u) {
                let v = raw * dp.scale_g + dp.offset_g;
                sum_v.y = sum_v.y + v * area;
                sum_w.y = sum_w.y + area;
            } else {
                let v = raw * dp.scale_b + dp.offset_b;
                sum_v.z = sum_v.z + v * area;
                sum_w.z = sum_w.z + area;
            }
        }
    }

    let vr = select(0.0, sum_v.x / sum_w.x, sum_w.x > 0.0);
    let vg = select(0.0, sum_v.y / sum_w.y, sum_w.y > 0.0);
    let vb = select(0.0, sum_v.z / sum_w.z, sum_w.z > 0.0);

    strip_drizzle_w[out_idx] = vec4<u32>(
        pack2x16float(vec2<f32>(vr, sum_w.x)),
        pack2x16float(vec2<f32>(vg, sum_w.y)),
        pack2x16float(vec2<f32>(vb, sum_w.z)),
        0u,
    );
}

// ---------- Kernel 5: Per-channel weighted Winsorized stacking for Bayer Drizzle ----------

@group(0) @binding(0) var<storage, read> strip_drizzle_s: array<vec4<u32>>;
@group(0) @binding(1) var<storage, read> dz_weights_s: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read_write> dz_out_r: array<f32>;
@group(0) @binding(3) var<storage, read_write> dz_out_g: array<f32>;
@group(0) @binding(4) var<storage, read_write> dz_out_b: array<f32>;
@group(0) @binding(5) var<uniform> dz_sp: StackParams;

@compute @workgroup_size(256, 1, 1)
fn drizzle_stack_strip(@builtin(global_invocation_id) gid: vec3<u32>) {
    let pix = gid.x;
    if (pix >= dz_sp.n_pixels) {
        return;
    }
    let tile_id = pix >> 5u;
    let lane = pix & 31u;
    let tile_base = tile_id * dz_sp.n_frames * 32u + lane;

    var count = vec3<u32>(0u);
    var v0 = vec3<f32>(0.0);
    var sum_d = vec3<f32>(0.0);
    var sum_d2 = vec3<f32>(0.0);

    for (var f: u32 = 0u; f < dz_sp.n_frames; f = f + 1u) {
        let p = strip_drizzle_s[tile_base + f * 32u];
        let r_vw = unpack2x16float(p.x);
        let g_vw = unpack2x16float(p.y);
        let b_vw = unpack2x16float(p.z);
        let v = vec3<f32>(r_vw.x, g_vw.x, b_vw.x);
        let valid = vec3<bool>(r_vw.y > 0.0, g_vw.y > 0.0, b_vw.y > 0.0);
        let is_first = valid & (count == vec3<u32>(0u));
        v0 = select(v0, v, is_first);
        let d = select(vec3<f32>(0.0), v - v0, valid);
        sum_d = sum_d + d;
        sum_d2 = sum_d2 + d * d;
        count = count + select(vec3<u32>(0u), vec3<u32>(1u), valid);
    }

    if (all(count == vec3<u32>(0u))) {
        dz_out_r[pix] = 0.0;
        dz_out_g[pix] = 0.0;
        dz_out_b[pix] = 0.0;
        return;
    }

    let inv_n = 1.0 / max(vec3<f32>(count), vec3<f32>(1.0));
    let mean_d = sum_d * inv_n;
    var center = v0 + mean_d;
    var sigma = sqrt(max((sum_d2 - sum_d * mean_d) * inv_n, vec3<f32>(0.0)));
    var done = (count <= vec3<u32>(2u)) | (sigma < vec3<f32>(1e-7));

    for (var it: u32 = 0u; it < dz_sp.max_iters; it = it + 1u) {
        if (all(done)) {
            break;
        }
        let lo = center - 1.5 * sigma;
        let hi = center + 1.5 * sigma;
        var w_sum = vec3<f32>(0.0);
        var w_sum2 = vec3<f32>(0.0);
        for (var f: u32 = 0u; f < dz_sp.n_frames; f = f + 1u) {
            let p = strip_drizzle_s[tile_base + f * 32u];
            let r_vw = unpack2x16float(p.x);
            let g_vw = unpack2x16float(p.y);
            let b_vw = unpack2x16float(p.z);
            let v = vec3<f32>(r_vw.x, g_vw.x, b_vw.x);
            let valid = vec3<bool>(r_vw.y > 0.0, g_vw.y > 0.0, b_vw.y > 0.0);
            let vc = clamp(v, lo, hi);
            let d = select(vec3<f32>(0.0), vc - center, valid);
            w_sum = w_sum + d;
            w_sum2 = w_sum2 + d * d;
        }
        let w_mean = w_sum * inv_n;
        let new_center = center + w_mean;
        let new_sigma = 1.134 * sqrt(max((w_sum2 - w_sum * w_mean) * inv_n, vec3<f32>(0.0)));
        let conv = abs(new_sigma - sigma) <= 1e-5 * max(sigma, vec3<f32>(1e-6));
        center = select(new_center, center, done);
        sigma = select(new_sigma, sigma, done);
        done = done | conv | (sigma < vec3<f32>(1e-7));
    }

    let lo_cut = center - dz_sp.sigma_low * sigma;
    let hi_cut = center + dz_sp.sigma_high * sigma;
    let keep_all = (count <= vec3<u32>(2u)) | (sigma < vec3<f32>(1e-7));
    var wsum = vec3<f32>(0.0);
    var vsum = vec3<f32>(0.0);
    for (var f: u32 = 0u; f < dz_sp.n_frames; f = f + 1u) {
        let p = strip_drizzle_s[tile_base + f * 32u];
        let r_vw = unpack2x16float(p.x);
        let g_vw = unpack2x16float(p.y);
        let b_vw = unpack2x16float(p.z);
        let v = vec3<f32>(r_vw.x, g_vw.x, b_vw.x);
        let dw = vec3<f32>(r_vw.y, g_vw.y, b_vw.y);
        let valid = dw > vec3<f32>(0.0);
        let keep = valid & (keep_all | ((v >= lo_cut) & (v <= hi_cut)));
        let w = select(vec3<f32>(0.0), dw * dz_weights_s[f].xyz, keep);
        vsum = vsum + v * w;
        wsum = wsum + w;
    }
    let fallback = select(vec3<f32>(0.0), center, count > vec3<u32>(0u));
    let out_val = select(fallback, vsum / max(wsum, vec3<f32>(1e-30)), wsum > vec3<f32>(0.0));
    dz_out_r[pix] = out_val.x;
    dz_out_g[pix] = out_val.y;
    dz_out_b[pix] = out_val.z;
}
