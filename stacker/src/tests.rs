use std::path::{Path, PathBuf};

use crate::calib::{
    debayer_rcd_band_f16, f16_to_f32, f32_to_f16, pack_cfa_f16, stack_master_frames, BayerPattern,
};
use crate::color::{detect_stars_lum, siegel_slopes, tan_project_deg, TanWcs};
use crate::darks::{format_duration, is_fits_name, matches_glob};
use crate::fits::{
    read_fits, read_header, write_hwc_f32_fits, write_mono_f32_fits, write_rgb_f32_fits, FitsHeader,
};
use crate::mosaic::{largest_rectangle, mean_pointing, separation_deg, spread, valid_mask_planes, FramePointing};

fn tmp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "darkroom_test_{}_{}",
        name,
        std::process::id()
    ));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn test_fits_roundtrip_and_privacy_allowlist() {
    let dir = tmp_dir("fits_rt");
    let p_mono = dir.join("mono.fit");
    let mut hdr = FitsHeader::default();
    hdr.set_f64("EXPTIME", 30.0);
    hdr.set_f64("GAIN", 200.0);
    hdr.set_f64("CCD-TEMP", 12.5);
    hdr.set_str("BAYERPAT", "GRBG");
    // Privacy-sensitive keys must not survive write allowlist.
    hdr.set_f64("SITELAT", 37.7749);
    hdr.set_f64("SITELONG", -122.4194);
    hdr.set_str("DEVID", "SECRET-123");

    let w = 16;
    let h = 12;
    let data: Vec<f32> = (0..w * h).map(|i| i as f32 / (w * h) as f32).collect();
    write_mono_f32_fits(&p_mono, w, h, &data, Some(&hdr), None, &[]).unwrap();

    let h_only = read_header(&p_mono).unwrap();
    assert_eq!(h_only.get_f64("EXPTIME"), Some(30.0));
    assert_eq!(h_only.get_str("BAYERPAT"), Some("GRBG"));
    assert!(h_only.get_f64("SITELAT").is_none());
    assert!(h_only.get_f64("SITELONG").is_none());
    assert!(h_only.get_str("DEVID").is_none());

    let img = read_fits(&p_mono).unwrap();
    assert_eq!(
        (img.header.width, img.header.height, img.header.channels),
        (w, h, 1)
    );
    for (a, b) in img.data.iter().zip(data.iter()) {
        assert!((a - b).abs() < 1e-6);
    }

    // 3D RGB round-trip
    let p_rgb = dir.join("rgb.fit");
    let r = vec![0.25f32; w * h];
    let g = vec![0.50f32; w * h];
    let b = vec![0.75f32; w * h];
    write_rgb_f32_fits(&p_rgb, w, h, &r, &g, &b, Some(&hdr), None, &[]).unwrap();
    let img_rgb = read_fits(&p_rgb).unwrap();
    assert_eq!(img_rgb.header.channels, 3);
    assert!((img_rgb.data[0] - 0.25).abs() < 1e-6);
    assert!((img_rgb.data[w * h] - 0.50).abs() < 1e-6);
    assert!((img_rgb.data[2 * w * h] - 0.75).abs() < 1e-6);

    // HWC write round-trip
    let p_hwc = dir.join("hwc.fit");
    let mut hwc = vec![0.0f32; w * h * 3];
    for i in 0..w * h {
        hwc[i * 3] = 0.1;
        hwc[i * 3 + 1] = 0.2;
        hwc[i * 3 + 2] = 0.3;
    }
    write_hwc_f32_fits(&p_hwc, w, h, &hwc, Some(&hdr), &[]).unwrap();
    let img_hwc = read_fits(&p_hwc).unwrap();
    assert!((img_hwc.data[0] - 0.1).abs() < 1e-6);
    assert!((img_hwc.data[w * h] - 0.2).abs() < 1e-6);
    assert!((img_hwc.data[2 * w * h] - 0.3).abs() < 1e-6);

    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn test_f16_and_rcd_debayer_constant_field() {
    for &v in &[0.0f32, 0.001, 0.125, 0.5, 0.999, 1.0] {
        let rt = f16_to_f32(f32_to_f16(v));
        assert!((rt - v).abs() < 1e-3, "f16 roundtrip failed for {v}: got {rt}");
    }

    let w = 24;
    let h = 24;
    let target_rgb = [0.2f32, 0.5f32, 0.8f32];
    for pat in [
        BayerPattern::Rggb,
        BayerPattern::Grbg,
        BayerPattern::Gbrg,
        BayerPattern::Bggr,
    ] {
        let mut cfa = vec![0.0f32; w * h];
        for y in 0..h {
            for x in 0..w {
                let c = pat.color(x, y) as usize;
                cfa[y * w + x] = target_rgb[c];
            }
        }
        let packed = pack_cfa_f16(&cfa);
        let rgb = debayer_rcd_band_f16(&packed, w, h, 0, h, pat);
        // Check interior pixels away from 2px border
        for y in 4..h - 4 {
            for x in 4..w - 4 {
                let px = rgb[y * w + x];
                assert!((px[0] - target_rgb[0]).abs() < 2e-3, "pat={pat:?} R mismatch");
                assert!((px[1] - target_rgb[1]).abs() < 2e-3, "pat={pat:?} G mismatch");
                assert!((px[2] - target_rgb[2]).abs() < 2e-3, "pat={pat:?} B mismatch");
            }
        }
    }
}

#[test]
fn test_stack_master_frames_rejects_outlier() {
    let dir = tmp_dir("master_stack");
    let w = 8;
    let h = 8;
    let mut hdr = FitsHeader::default();
    hdr.set_f64("EXPTIME", 30.0);
    let mut files = Vec::new();
    for i in 0..7 {
        let p = dir.join(format!("dark_{i}.fit"));
        let mut data = vec![0.10f32; w * h];
        if i == 3 {
            // Cosmic ray outlier at pixel (4, 4)
            data[4 * w + 4] = 0.95;
        }
        write_mono_f32_fits(&p, w, h, &data, Some(&hdr), None, &[]).unwrap();
        files.push(p);
    }
    let out = dir.join("master_dark.fit");
    stack_master_frames("dark", &files, &out, None).unwrap();
    let master = read_fits(&out).unwrap();
    // Outlier should be rejected so pixel (4, 4) stays ~0.10
    assert!((master.data[4 * w + 4] - 0.10).abs() < 0.01);
    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn test_darks_helpers() {
    assert!(is_fits_name("Light_001.fit"));
    assert!(is_fits_name("Light_001.FITS"));
    assert!(!is_fits_name("readme.txt"));
    assert!(matches_glob("Light_M31_30s.fit", "Light_*.fit"));
    assert!(!matches_glob("Dark_30s.fit", "Light_*.fit"));
    assert_eq!(format_duration(60.0), "1 min");
    assert_eq!(format_duration(300.0), "5 min");
    assert_eq!(format_duration(3600.0 * 3.0 + 22.0 * 60.0), "3 h 22 min");
}

#[test]
fn test_wcs_siegel_and_star_detection() {
    // TAN WCS round-trip
    let wcs = TanWcs {
        crpix1: 500.0,
        crpix2: 400.0,
        crval1: 83.82,
        crval2: -5.39,
        cd: [[-0.001, 0.0001], [0.0001, 0.001]],
    };
    let (ra, dec) = wcs.pixel_to_sky(620.5, 310.25);
    let (px, py) = wcs.sky_to_pixel(ra, dec).unwrap();
    assert!((px - 620.5).abs() < 1e-5);
    assert!((py - 310.25).abs() < 1e-5);
    let (xi, eta) = tan_project_deg(84.0, -5.0, 83.82, -5.39).unwrap();
    assert!(xi.abs() > 0.0 && eta.abs() > 0.0);

    // Siegel repeated median with 30% gross outliers
    let mut x = Vec::new();
    let mut y = Vec::new();
    for i in 0..20 {
        let xv = i as f64 * 0.1;
        x.push(xv);
        if i % 4 == 0 {
            y.push(100.0); // gross outlier
        } else {
            y.push(2.5 * xv + 0.7);
        }
    }
    let (slope, intercept) = siegel_slopes(&y, &x);
    assert!((slope - 2.5).abs() < 0.05, "slope={slope}");
    assert!((intercept - 0.7).abs() < 0.05, "intercept={intercept}");

    // Star detection on synthetic Gaussian stars
    let w = 128;
    let h = 128;
    let mut lum = vec![0.01f32; w * h];
    let true_stars = [(32.3, 44.7, 0.8), (90.6, 80.2, 0.6), (64.0, 25.4, 0.7)];
    for &(sx, sy, amp) in &true_stars {
        for y in 0..h {
            for x in 0..w {
                let dx = x as f64 - sx;
                let dy = y as f64 - sy;
                lum[y * w + x] += (amp * (-0.5 * (dx * dx + dy * dy) / (1.8 * 1.8)).exp()) as f32;
            }
        }
    }
    let (found, _bg) = detect_stars_lum(&lum, w, h, 20);
    assert!(found.len() >= 3, "expected >=3 stars, found {}", found.len());
    for &(tx, ty, _) in &true_stars {
        let best = found
            .iter()
            .map(|&(fx, fy)| (fx - tx).hypot(fy - ty))
            .fold(f64::INFINITY, f64::min);
        assert!(best < 0.25, "star ({tx},{ty}) missed, nearest err={best}");
    }
}

#[test]
fn test_mosaic_spread() {
    // S50 Pro: 2160 px short side at 2.30"/px (260 mm, 2.9 um) = 1.38 deg.
    let at = |ra: f64, dec: f64| FramePointing { ra, dec, width: 2160, height: 3840 };
    let dithered: Vec<_> = (0..100)
        .map(|i| at(83.8 + 0.02 * (i as f64).sin(), -5.4 + 0.02 * (i as f64 * 1.3).cos()))
        .collect();
    let s = spread(&dithered, 260.0, 2.9).unwrap();
    assert!(!s.is_mosaic && s.spread_deg < 0.05, "{s:?}");
    assert!((s.field_deg - 1.38).abs() < 0.01, "{s:?}");

    // Two stray frames far away don't make a mosaic.
    let mut strays = dithered.clone();
    strays.push(at(86.0, -4.0));
    strays.push(at(82.0, -7.0));
    assert!(!spread(&strays, 260.0, 2.9).unwrap().is_mosaic);

    // Two panels overlapping by 20%: centres 0.8 field apart.
    let pair: Vec<_> = (0..40).map(|i| at(83.5 + 1.1 * (i % 2) as f64, -5.4)).collect();
    assert!(spread(&pair, 260.0, 2.9).unwrap().is_mosaic);

    // Too few frames to tell.
    assert!(!spread(&pair[..3], 260.0, 2.9).unwrap().is_mosaic);
}

#[test]
fn test_mosaic_geometry() {
    // Largest rectangle in an 8x8 mask with a 2x2 cutout in top-left
    let mut mask = vec![true; 64];
    for y in 0..2 {
        for x in 0..2 {
            mask[y * 8 + x] = false;
        }
    }
    let (_, _, rw, rh) = largest_rectangle(&mask, 8, 8);
    assert_eq!(rw * rh, 48);

    // Valid mask planes
    let p0 = vec![0.5f32; 16];
    let vm = valid_mask_planes(&[&p0], 4, 4, 0);
    assert!(vm.iter().all(|&v| v));

    // Spherical separation & RA wrap-around mean
    assert!((separation_deg(0.0, 0.0, 0.0, 1.0) - 1.0).abs() < 1e-6);
    let (mra, mdec) = mean_pointing(&[(359.5, 10.0), (0.5, 10.0)]);
    assert!(!(0.01..=359.99).contains(&mra), "mra={mra}");
    assert!((mdec - 10.0).abs() < 0.01);
}

fn fits_bytes(cards: &[String], data: &[u8]) -> Vec<u8> {
    let mut h = String::new();
    for c in cards {
        h.push_str(&format!("{c:<80}"));
    }
    h.push_str(&format!("{:<80}", "END"));
    let mut out = h.into_bytes();
    out.resize(out.len().div_ceil(2880) * 2880, b' ');
    out.extend_from_slice(data);
    out.resize(out.len().div_ceil(2880) * 2880, 0);
    out
}

fn small_fits_cards() -> Vec<String> {
    ["SIMPLE  =                    T", "BITPIX  =                   16", "NAXIS   =                    2",
     "NAXIS1  =                    4", "NAXIS2  =                    2"]
        .iter()
        .map(|s| s.to_string())
        .collect()
}

#[test]
fn test_fits_header_with_non_ascii_bytes_reads() {
    let dir = tmp_dir("fits_nonascii");
    let mut cards = small_fits_cards();
    cards.push("OBSERVER= 'x'".to_string());
    let mut bytes = fits_bytes(&cards, &[0u8; 16]);
    // a Latin-1 byte at column 0 of the OBSERVER card, and one inside the value
    bytes[5 * 80] = 0xE9;
    bytes[5 * 80 + 12] = 0xB0;
    let p = dir.join("a.fit");
    std::fs::write(&p, &bytes).unwrap();
    let img = crate::fits::read_fits(&p).expect("non-ASCII header bytes must not panic or fail");
    assert_eq!((img.header.width, img.header.height), (4, 2));
    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn test_fits_header_larger_than_file_is_an_error() {
    let dir = tmp_dir("fits_trunc");
    let mut cards = small_fits_cards();
    cards[3] = "NAXIS1  =               400000".to_string();
    cards[4] = "NAXIS2  =               400000".to_string();
    let p = dir.join("a.fit");
    std::fs::write(&p, fits_bytes(&cards, &[0u8; 16])).unwrap();
    let e = crate::fits::read_fits(&p).expect_err("must refuse").to_string();
    assert!(e.contains("truncated or damaged"), "{e}");
    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn test_spcc_digest_skips_case_collisions_and_is_order_free() {
    use crate::models::spcc_entries_digest;
    let e = |a: &str, h: &str| (a.to_string(), h.to_string());
    let base = vec![e("osc_sensors/a.json", "11"), e("wb_refs/b.json", "22")];
    let mut more = base.clone();
    more.push(e("wb_refs/Star_M9iii.json", "33"));
    more.push(e("wb_refs/Star_m9iii.json", "44"));
    more.reverse();
    assert_eq!(spcc_entries_digest(&base), spcc_entries_digest(&more));
    let mut changed = base.clone();
    changed[0].1 = "12".into();
    assert_ne!(spcc_entries_digest(&base), spcc_entries_digest(&changed));
}

#[test]
fn test_fast_fits_u16_decode_is_bit_exact() {
    let mut raw = Vec::with_capacity(65536 * 2);
    for v in i16::MIN..=i16::MAX {
        raw.extend_from_slice(&v.to_be_bytes());
    }
    let mut fast = vec![0.0f32; 65536];
    crate::fits::decode_pixels(&raw, 16, 1.0, 32768.0, &mut fast, Path::new("mem.fit")).unwrap();
    let inv = 1.0_f64 / 65535.0;
    for (i, v) in (i16::MIN..=i16::MAX).enumerate() {
        let ref_val = ((v as f64 + 32768.0) * inv) as f32;
        assert_eq!(
            fast[i].to_bits(),
            ref_val.to_bits(),
            "mismatch at i16={v}: fast={} ref={ref_val}",
            fast[i]
        );
    }
}

#[test]
fn test_calibrate_cfa_rows_and_fits_direct_match_full_frame() {
    use std::sync::Arc;
    use crate::calib::{pack_cfa_f16, CalibrationContext};
    use crate::framestore::{FitsFrameSource, FrameStore};

    let dir = tmp_dir("fits_direct");
    let (w, h) = (32usize, 48usize);
    let npix = w * h;

    // Synthetic dark with hot/cold pixels scattered across rows including boundaries
    let mut dark = vec![0.02f32; npix];
    for y in 0..h {
        for x in 0..w {
            dark[y * w + x] += ((x * 7 + y * 13) % 11) as f32 * 0.0005;
        }
    }
    dark[2 * w + 5] = 0.90;
    dark[15 * w + 10] = 0.95;
    dark[16 * w + 11] = 0.0;
    dark[31 * w + 20] = 0.88;
    dark[46 * w + 14] = 0.92;

    let mut flat = vec![0.5f32; npix];
    for y in 0..h {
        for x in 0..w {
            flat[y * w + x] = 0.4 + 0.2 * (x as f32 / w as f32);
        }
    }

    let calib = Arc::new(
        CalibrationContext::new(w, h, BayerPattern::Grbg, Some(dark), None, Some(flat), 3.0)
            .unwrap(),
    );
    assert!(calib.bad_pixels.len() >= 4, "expected hot pixels flagged");

    let mut hdr = FitsHeader::default();
    hdr.set_str("BAYERPAT", "GRBG");

    let mut sources = Vec::new();
    let mut ram_store = FrameStore::new(2, w, h, true, &dir).unwrap();
    for f_idx in 0..2 {
        let p = dir.join(format!("sub_{f_idx}.fit"));
        let mut raw_data = vec![0.0f32; npix];
        for y in 0..h {
            for x in 0..w {
                raw_data[y * w + x] =
                    0.05 + (f_idx as f32) * 0.03 + ((x * 3 + y * 5) % 97) as f32 * 0.004;
            }
        }
        write_mono_f32_fits(&p, w, h, &raw_data, Some(&hdr), None, &[]).unwrap();
        let img = read_fits(&p).unwrap();
        sources.push(FitsFrameSource {
            path: p,
            data_offset: img.header.data_offset,
            bitpix: img.header.bitpix,
            bscale: img.header.bscale,
            bzero: img.header.bzero,
            calib_idx: 0,
        });
        let mut full = img.data;
        calib.calibrate_cfa(&mut full);
        ram_store.put(f_idx, pack_cfa_f16(&full)).unwrap();
    }

    let first_path = sources[0].path.clone();
    let mut direct = FrameStore::new_fits_direct(sources, w, h, Arc::clone(&calib));
    // Force small read-ahead budget (8 rows/frame) so refills happen in both directions
    direct.set_read_budget((2 * w * 2 * 8) as u64);

    for &(y0, rows) in &[(0, 5), (4, 6), (14, 5), (30, 6), (40, 8), (12, 7), (0, h)] {
        for fi in 0..2 {
            let expected = ram_store.read_rows(fi, y0, rows).unwrap();
            let got = direct.read_rows(fi, y0, rows).unwrap();
            assert_eq!(got, expected, "FitsDirect mismatch frame={fi} rows={y0}+{rows}");
        }
    }

    // Mix a cached slot with a streamed slot and change their stacking order.
    direct.put(0, ram_store.read_rows(0, 0, h).unwrap()).unwrap();
    direct.keep(&[1, 0]);
    std::fs::remove_file(first_path).unwrap();
    for (i, slot) in [1, 0].into_iter().enumerate() {
        assert_eq!(direct.read_rows(i, 11, 9).unwrap(), ram_store.read_rows(slot, 11, 9).unwrap());
    }

    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn test_list_subs_discovers_multi_night_subdirs() {
    let dir = tmp_dir("multi_night_subs");
    std::fs::create_dir_all(dir.join("2026-11-15")).unwrap();
    std::fs::create_dir_all(dir.join("2026-11-20")).unwrap();
    std::fs::create_dir_all(dir.join("darks")).unwrap();
    std::fs::create_dir_all(dir.join(".hidden")).unwrap();

    std::fs::write(dir.join("2026-11-15/Light_001.fit"), b"x").unwrap();
    std::fs::write(dir.join("2026-11-20/Light_002.fit"), b"x").unwrap();
    std::fs::write(dir.join("darks/Light_dark.fit"), b"x").unwrap();
    std::fs::write(dir.join(".hidden/Light_hid.fit"), b"x").unwrap();

    let found = crate::darks::list_subs(&dir, "Light_*.fit");
    assert_eq!(found.len(), 2, "expected 2 night subs, got {found:?}");
    assert!(found.iter().all(|p| !p.to_string_lossy().contains("darks")));
    assert!(found.iter().all(|p| !p.to_string_lossy().contains(".hidden")));

    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn test_select_dark_candidates_multi_temp() {
    use crate::darks::select_dark_candidates;
    let dir = tmp_dir("multi_temp_darks");
    let lib = dir.join("darklibrary");
    std::fs::create_dir_all(&lib).unwrap();

    // Create two 20C darks (different dates) and one 10C dark, plus one light sub.
    let img = vec![0.01f32; 16 * 16];
    let make_fits = |p: &std::path::Path, exp: f64, gain: f64, temp: f64, date: &str| {
        let mut h = FitsHeader::default();
        h.cards.insert("EXPTIME".into(), format!("{exp}"));
        h.cards.insert("GAIN".into(), format!("{gain}"));
        h.cards.insert("CCD-TEMP".into(), format!("{temp}"));
        h.cards.insert("DATE-OBS".into(), date.into());
        crate::fits::write_mono_f32_fits(p, 16, 16, &img, Some(&h), None, &[]).unwrap();
    };
    make_fits(&lib.join("dark_10s_g80_10C_2026-11-01.fit"), 10.0, 80.0, 10.0, "2026-11-01T00:00:00");
    make_fits(&lib.join("dark_10s_g80_20C_2026-10-01.fit"), 10.0, 80.0, 20.0, "2026-10-01T00:00:00");
    make_fits(&lib.join("dark_10s_g80_20C_2026-12-01.fit"), 10.0, 80.0, 20.0, "2026-12-01T00:00:00");
    let light = dir.join("light.fit");
    make_fits(&light, 10.0, 80.0, 15.0, "2026-12-05T00:00:00");
    let mut meta = crate::config::CameraMeta::default();
    meta.darks_glob = "*.fit".into();
    let surv = crate::darks::survey(&[light]).unwrap();

    let cands = select_dark_candidates(&lib, &meta, Some(10.0), Some(80.0), Some(&surv)).unwrap();
    assert_eq!(cands.len(), 2, "expected 1 candidate per distinct temperature");
    assert!((cands[0].temp.unwrap() - 10.0).abs() < 0.1);
    assert!((cands[1].temp.unwrap() - 20.0).abs() < 0.1);
    assert!(
        cands[1].path.to_string_lossy().contains("2026-12-01"),
        "expected newest 20C dark, got {:?}",
        cands[1].path
    );

    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn test_pack_cfa_f16_matches_scalar_bit_exact() {
    use crate::calib::{f32_to_f16, pack_cfa_f16};
    let mut vals = vec![
        0.0f32, -0.0, 1.0, -1.0, 0.0001, 0.123456, 65504.0, 1e9, -1e9, 1e-7, 0.5, 0.9999,
        123.45, -42.25, 3.14159, 2.71828, 0.000061035, 0.00001, 0.75,
    ];
    for i in 0..100 {
        vals.push((i as f32 - 50.0) * 0.0137);
    }
    let packed = pack_cfa_f16(&vals);
    assert_eq!(packed.len(), vals.len());
    for (idx, (&v, &got)) in vals.iter().zip(packed.iter()).enumerate() {
        let want = f32_to_f16(v);
        assert_eq!(got, want, "mismatch at idx {idx} for val {v}: got {got:#06x} want {want:#06x}");
    }
}

#[test]
fn test_pass1_blocks_and_fits_direct_blocks_match_whole_frame() {
    use std::sync::Arc;
    use crate::calib::{cfa_channel_stats, pack_cfa_f16, CalibrationContext};
    use crate::fits::read_fits_raw;
    use crate::framestore::{FitsFrameSource, FrameStore};
    use crate::stars::analyze_cfa_with_buf;

    // Taller than several 32-row blocks, with an odd height so the last block is short.
    let dir = tmp_dir("pass1_blocks");
    let (w, h) = (40usize, 101usize);
    let npix = w * h;
    let mut dark = vec![0.02f32; npix];
    for (i, d) in dark.iter_mut().enumerate() {
        *d += (i % 13) as f32 * 0.0004;
    }
    // Hot pixels next to block edges (rows 31, 32, 33, 64) and at the frame edges.
    for &(y, x) in &[(1usize, 3usize), (31, 7), (32, 20), (33, 9), (64, 30), (99, 12)] {
        dark[y * w + x] = 0.9;
    }
    let calib = Arc::new(
        CalibrationContext::new(w, h, BayerPattern::Rggb, Some(dark), None, None, 3.0).unwrap(),
    );
    assert!(calib.bad_pixels.len() >= 6, "expected the hot pixels flagged");

    let mut raw_data = vec![0.0f32; npix];
    for y in 0..h {
        for x in 0..w {
            raw_data[y * w + x] = 0.05 + ((x * 3 + y * 7) % 89) as f32 * 0.003;
        }
    }
    raw_data[50 * w + 20] = 0.8; // a "star"
    let p = dir.join("sub.fit");
    write_mono_f32_fits(&p, w, h, &raw_data, None, None, &[]).unwrap();

    // Whole frame, step by step.
    let img = read_fits(&p).unwrap();
    let mut full = img.data.clone();
    calib.calibrate_cfa(&mut full);
    let (med_w, mad_w) = cfa_channel_stats(&full, w, h, BayerPattern::Rggb);
    let mut lum_w = Vec::new();
    let _ = analyze_cfa_with_buf(&full, w, h, BayerPattern::Rggb, 200, &mut lum_w);
    let packed_w = pack_cfa_f16(&full);

    // Block-wise.
    let mut raw = Vec::new();
    let hdr = read_fits_raw(&p, &mut raw).unwrap();
    let (mut block, mut lum_b) = (Vec::new(), Vec::new());
    let mut packed_b = vec![0u16; npix];
    let (med_b, mad_b, noise_b) = crate::stack::pass1_blocks(
        &raw, &hdr, &p, &calib, BayerPattern::Rggb, &mut block, &mut lum_b, Some(&mut packed_b),
    )
    .unwrap();
    assert_eq!(packed_b, packed_w, "packed frames differ");
    assert_eq!(lum_b, lum_w, "luminance differs");
    assert_eq!((med_b, mad_b), (med_w, mad_w), "colour statistics differ");
    let noise_w = crate::noise::cfa_noise(&full, w, h, BayerPattern::Rggb);
    assert_eq!(noise_b, noise_w, "noise differs");
    assert!(noise_b.iter().all(|&n| n > 0.0), "noise not measured: {noise_b:?}");

    // Re-reading the sub during stacking, with windows of about 70 rows (several blocks).
    let src = FitsFrameSource {
        path: p.clone(),
        data_offset: img.header.data_offset,
        bitpix: img.header.bitpix,
        bscale: img.header.bscale,
        bzero: img.header.bzero,
        calib_idx: 0,
    };
    let mut direct = FrameStore::new_fits_direct(vec![src], w, h, Arc::clone(&calib));
    direct.set_read_budget((w * 2 * 70) as u64);
    for &(y0, rows) in &[(0usize, 10usize), (30, 40), (60, 41), (0, h)] {
        let got = direct.read_rows(0, y0, rows).unwrap();
        assert_eq!(got, packed_w[y0 * w..(y0 + rows) * w].to_vec(), "rows {y0}+{rows} differ");
    }
    let _ = std::fs::remove_dir_all(&dir);
}
