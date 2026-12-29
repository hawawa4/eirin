//! The plate solution of a stack. A sub that was plate-solved (by Siril, say) carries a solution
//! for its own pixels; the stack's pixels are those of its canvas, which starts elsewhere and is
//! laid out from the reference sub. So a solution is never copied: it is carried through the
//! registration to the canvas and fitted again there.

use crate::color::{fit_affine_lsq, tan_project_deg, TanWcs};
use crate::fits::FitsHeader;
use crate::register::{Canvas, Registration};

/// Points along each side of the grid a solution is carried over with.
const GRID: usize = 9;

const WCS_KEYS: &[&str] = &[
    "CTYPE1", "CTYPE2", "CUNIT1", "CUNIT2", "CRVAL1", "CRVAL2", "CRPIX1", "CRPIX2", "CDELT1", "CDELT2", "CD1_1",
    "CD1_2", "CD2_1", "CD2_2", "PC1_1", "PC1_2", "PC2_1", "PC2_2", "CROTA1", "CROTA2", "PLTSOLVD",
];

/// Take out every card of a plate solution. The pointing (`RA`, `DEC` and their `EQUINOX`) stays.
pub fn clear(hdr: &mut FitsHeader) {
    for key in WCS_KEYS {
        hdr.remove(key);
    }
}

/// Make `wcs` the plate solution of a picture of `w` x `h` pixels, in place of whatever was there.
pub fn set(hdr: &mut FitsHeader, wcs: &TanWcs, w: usize, h: usize) {
    clear(hdr);
    hdr.set_str("CTYPE1", "RA---TAN");
    hdr.set_str("CTYPE2", "DEC--TAN");
    hdr.set_str("CUNIT1", "deg");
    hdr.set_str("CUNIT2", "deg");
    hdr.set_f64("EQUINOX", 2000.0);
    hdr.set_f64("CRVAL1", wcs.crval1);
    hdr.set_f64("CRVAL2", wcs.crval2);
    hdr.set_f64("CRPIX1", wcs.crpix1);
    hdr.set_f64("CRPIX2", wcs.crpix2);
    hdr.set_f64("CD1_1", wcs.cd[0][0]);
    hdr.set_f64("CD1_2", wcs.cd[0][1]);
    hdr.set_f64("CD2_1", wcs.cd[1][0]);
    hdr.set_f64("CD2_2", wcs.cd[1][1]);
    hdr.set_str("PLTSOLVD", "T");
    point_at_centre(hdr, w, h);
}

/// Set `RA` and `DEC`, which say where the middle of the picture is, from its plate solution:
/// a mosaic's reference point is elsewhere, and cropping moves the middle. Without a solution
/// they stay.
pub fn point_at_centre(hdr: &mut FitsHeader, w: usize, h: usize) {
    if let Some(wcs) = SubWcs::from_header(hdr) {
        let (ra, dec) = wcs.pixel_to_sky((w as f64 - 1.0) * 0.5, (h as f64 - 1.0) * 0.5);
        hdr.set_f64("RA", ra);
        hdr.set_f64("DEC", dec);
    }
}

/// A sub's own plate solution: TAN, with the SIP distortion when the header has it.
#[derive(Debug, Clone)]
pub struct SubWcs {
    tan: TanWcs,
    /// SIP terms (power of x, power of y, coefficient) for each axis.
    sip: [Vec<(i32, i32, f64)>; 2],
}

impl SubWcs {
    /// None when the header has no solution, or one in a form not known here.
    pub fn from_header(hdr: &FitsHeader) -> Option<Self> {
        if !hdr.get_str("CTYPE1")?.starts_with("RA---TAN") || !hdr.get_str("CTYPE2")?.starts_with("DEC--TAN") {
            return None;
        }
        let num = |key: &str| hdr.get_f64(key);
        if num("EQUINOX").is_some_and(|e| e != 2000.0) || num("LONPOLE").is_some_and(|l| l != 180.0) {
            return None;
        }
        let keys = [["1_1", "1_2"], ["2_1", "2_2"]];
        let mut cd = [[0.0; 2]; 2];
        if keys.iter().flatten().any(|k| num(&format!("CD{k}")).is_some()) {
            for i in 0..2 {
                for j in 0..2 {
                    cd[i][j] = num(&format!("CD{}", keys[i][j])).unwrap_or(0.0);
                }
            }
        } else {
            if ["CROTA1", "CROTA2"].iter().any(|k| num(k).is_some_and(|v| v != 0.0)) {
                return None;
            }
            let cdelt = [num("CDELT1")?, num("CDELT2")?];
            for i in 0..2 {
                for j in 0..2 {
                    let unit = if i == j { 1.0 } else { 0.0 };
                    cd[i][j] = cdelt[i] * num(&format!("PC{}", keys[i][j])).unwrap_or(unit);
                }
            }
        }
        if (cd[0][0] * cd[1][1] - cd[0][1] * cd[1][0]).abs() < 1e-18 {
            return None;
        }
        let sip = ["A", "B"].map(|axis| {
            let order = num(&format!("{axis}_ORDER")).map_or(0, |o| o.clamp(0.0, 9.0) as i32);
            let mut terms = Vec::new();
            for p in 0..=order {
                for q in 0..=order - p {
                    if let Some(c) = num(&format!("{axis}_{p}_{q}")).filter(|c| *c != 0.0) {
                        terms.push((p, q, c));
                    }
                }
            }
            terms
        });
        Some(Self {
            tan: TanWcs {
                crval1: num("CRVAL1")?,
                crval2: num("CRVAL2")?,
                crpix1: num("CRPIX1")?,
                crpix2: num("CRPIX2")?,
                cd,
            },
            sip,
        })
    }

    /// Sky position (degrees) of a pixel, counted from 0.
    pub fn pixel_to_sky(&self, x: f64, y: f64) -> (f64, f64) {
        let (u, v) = (x - (self.tan.crpix1 - 1.0), y - (self.tan.crpix2 - 1.0));
        let bend = |terms: &[(i32, i32, f64)]| terms.iter().map(|&(p, q, c)| c * u.powi(p) * v.powi(q)).sum::<f64>();
        self.tan.pixel_to_sky(x + bend(&self.sip[0]), y + bend(&self.sip[1]))
    }
}

/// The solution of the stack's canvas, drizzled `drizzle` times, from the solution of one of its
/// subs of `w` x `h` pixels and that sub's registration. The reference is the canvas' centre.
pub fn on_canvas(
    sub: &SubWcs,
    reg: &Registration,
    w: usize,
    h: usize,
    canvas: &Canvas,
    drizzle: usize,
) -> Option<TanWcs> {
    let (cx, cy) = ((canvas.width as f64 - 1.0) * 0.5, (canvas.height as f64 - 1.0) * 0.5);
    // Pixels from the canvas' centre, and the sky, of a grid over the sub: inside it, where its
    // solution was measured, not over the canvas.
    let mut grid = Vec::with_capacity(GRID * GRID);
    for i in 0..GRID {
        for j in 0..GRID {
            let sx = (w - 1) as f64 * i as f64 / (GRID - 1) as f64;
            let sy = (h - 1) as f64 * j as f64 / (GRID - 1) as f64;
            let (rx, ry) = reg.src_to_ref.apply(sx, sy)?;
            let (ra, dec) = sub.pixel_to_sky(sx, sy);
            grid.push((rx - canvas.ox as f64 - cx, ry - canvas.oy as f64 - cy, ra, dec));
        }
    }
    // The first fit is around the sub's own centre and gives the sky at the canvas' centre; the
    // following ones are around that.
    let (mut ra0, mut dec0) = (sub.tan.crval1, sub.tan.crval2);
    let mut cd = [[0.0; 2]; 2];
    for _ in 0..3 {
        let mut pairs = Vec::with_capacity(grid.len());
        for &(dx, dy, ra, dec) in &grid {
            let (xi, eta) = tan_project_deg(ra, dec, ra0, dec0)?;
            pairs.push((dx, dy, xi, eta));
        }
        let (fx, fy) = fit_affine_lsq(&pairs)?;
        cd = [[fx[0], fx[1]], [fy[0], fy[1]]];
        let plane = TanWcs { crval1: ra0, crval2: dec0, crpix1: 1.0, crpix2: 1.0, cd: [[1.0, 0.0], [0.0, 1.0]] };
        (ra0, dec0) = plane.pixel_to_sky(fx[2], fy[2]);
    }
    let d = drizzle.max(1) as f64;
    Some(TanWcs {
        crval1: ra0,
        crval2: dec0,
        crpix1: cx * d + 0.5 * d + 0.5,
        crpix2: cy * d + 0.5 * d + 0.5,
        cd: cd.map(|row| row.map(|v| v / d)),
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::register::Homography;

    fn solved_header() -> FitsHeader {
        let mut h = FitsHeader::default();
        for (k, v) in [("CTYPE1", "RA---TAN-SIP"), ("CTYPE2", "DEC--TAN-SIP"), ("PLTSOLVD", "T")] {
            h.set_str(k, v);
        }
        // A real S30 Pro sub, solved by Siril. set_str: set_f64 would round the small terms.
        for (k, v) in [
            ("EQUINOX", "2000."), ("CRPIX1", "1080.5"), ("CRPIX2", "1920.5"),
            ("CRVAL1", "75.9858173816271"), ("CRVAL2", "1.65733547810372"), ("LONPOLE", "180."),
            ("CD1_1", "-0.00101624679448101"), ("CD1_2", "8.37197088500465E-05"),
            ("CD2_1", "-8.3869323405102E-05"), ("CD2_2", "-0.0010164681059163"),
            ("A_ORDER", "3"), ("A_2_0", "-6.63806183378332E-08"), ("A_0_2", "-2.68410395638742E-08"),
            ("A_3_0", "-2.98533000792041E-10"), ("A_1_2", "-2.0304767769245E-10"),
            ("B_ORDER", "3"), ("B_2_0", "-3.95346999326307E-08"), ("B_1_1", "-5.37447734115378E-08"),
            ("B_2_1", "-1.88118615888058E-10"), ("B_0_3", "-2.06471799024812E-10"),
            ("RA", "75.9858173816271"), ("DEC", "1.65733547810372"),
        ] {
            h.set_str(k, v);
        }
        h
    }

    /// A sub turned by `deg` and moved by (tx, ty) on the reference sub.
    fn registration(deg: f64, tx: f64, ty: f64) -> Registration {
        let (s, c) = deg.to_radians().sin_cos();
        let src_to_ref = Homography { m: [c, -s, tx, s, c, ty, 0.0, 0.0, 1.0] };
        Registration { ref_to_src: src_to_ref.invert().unwrap(), src_to_ref, inliers: 50, rms_px: 0.3 }
    }

    fn arcsec(a: (f64, f64), b: (f64, f64)) -> f64 {
        ((a.0 - b.0) * b.1.to_radians().cos()).hypot(a.1 - b.1) * 3600.0
    }

    #[test]
    fn a_sub_solution_lands_on_the_right_pixels_of_the_canvas() {
        let sub = SubWcs::from_header(&solved_header()).unwrap();
        let (w, h) = (2160, 3840);
        // A smaller canvas (min framing), a bigger one that starts before the reference (full),
        // and one drizzled; the solved sub isn't the reference.
        for (canvas, drizzle) in [
            (Canvas { ox: 92, oy: 113, width: 2021, height: 3726 }, 1),
            (Canvas { ox: -533, oy: -47, width: 2857, height: 3944 }, 1),
            (Canvas { ox: -35, oy: -4, width: 2259, height: 3927 }, 2),
        ] {
            let reg = registration(1.7, -143.0, 61.0);
            let out = on_canvas(&sub, &reg, w, h, &canvas, drizzle).unwrap();
            let d = drizzle as f64;
            for (sx, sy) in [(1079.5, 1919.5), (300.0, 500.0), (1900.0, 3400.0), (200.0, 3600.0)] {
                let (rx, ry) = reg.src_to_ref.apply(sx, sy).unwrap();
                // Pixel centres of a drizzled image: x -> (x + 0.5) * d - 0.5.
                let ox = (rx - canvas.ox as f64 + 0.5) * d - 0.5;
                let oy = (ry - canvas.oy as f64 + 0.5) * d - 0.5;
                let off = arcsec(out.pixel_to_sky(ox, oy), sub.pixel_to_sky(sx, sy));
                // What a plain TAN can't follow of the lens' distortion: about a pixel (3.7").
                assert!(off < 4.0, "{canvas:?} x{drizzle}: {off:.1} arcsec off at {sx}, {sy}");
            }
            let centre = ((canvas.width * drizzle) as f64 - 1.0) * 0.5;
            assert!((out.crpix1 - 1.0 - centre).abs() < 1e-9, "the reference is the canvas' centre");
        }
    }

    #[test]
    fn a_solution_across_ra_zero_is_carried_over() {
        let mut h = solved_header();
        h.set_f64("CRVAL1", 0.2);
        let sub = SubWcs::from_header(&h).unwrap();
        let canvas = Canvas { ox: -900, oy: 0, width: 3960, height: 3840 };
        let out = on_canvas(&sub, &registration(0.0, 0.0, 0.0), 2160, 3840, &canvas, 1).unwrap();
        for (x, y) in [(100.0, 1900.0), (2000.0, 1900.0)] {
            let (a, b) = (out.pixel_to_sky(x + 900.0, y), sub.pixel_to_sky(x, y));
            let dra = (a.0 - b.0 + 180.0).rem_euclid(360.0) - 180.0;
            assert!(dra.abs() * 3600.0 < 4.0 && (a.1 - b.1).abs() * 3600.0 < 4.0);
        }
    }

    #[test]
    fn unsolved_and_unknown_headers_give_nothing() {
        let mut only_pointing = FitsHeader::default();
        only_pointing.set_f64("RA", 75.9);
        only_pointing.set_f64("DEC", 1.6);
        assert!(SubWcs::from_header(&only_pointing).is_none());
        let mut other = solved_header();
        other.set_str("CTYPE1", "RA---ARC");
        assert!(SubWcs::from_header(&other).is_none());
        let mut jnow = solved_header();
        jnow.set_f64("EQUINOX", 2026.2);
        assert!(SubWcs::from_header(&jnow).is_none());
    }

    #[test]
    fn setting_and_clearing_leave_no_old_cards() {
        let mut h = solved_header();
        h.set_f64("CDELT1", 0.5);
        h.set_f64("CROTA2", 12.0);
        let wcs = TanWcs { crval1: 10.0, crval2: 20.0, crpix1: 5.0, crpix2: 6.0, cd: [[-0.001, 0.0], [0.0, 0.001]] };
        set(&mut h, &wcs, 9, 11);
        assert_eq!(h.get_str("CTYPE1"), Some("RA---TAN"));
        assert_eq!(h.get_f64("CRPIX1"), Some(5.0));
        assert_eq!(h.get_f64("RA"), Some(10.0), "the reference is the middle");
        assert!(h.get_str("CDELT1").is_none() && h.get_str("CROTA2").is_none());
        clear(&mut h);
        assert!(h.get_str("CTYPE1").is_none() && h.get_str("PLTSOLVD").is_none());
        assert_eq!(h.get_f64("RA"), Some(10.0), "the pointing stays");
        // A mosaic: the reference is 1000 rows (one degree of declination) below the middle.
        set(&mut h, &TanWcs { crpix2: 1.0, ..wcs }, 9, 2001);
        assert_eq!(h.get_f64("CRVAL2"), Some(20.0));
        assert!((h.get_f64("DEC").unwrap() - 21.0).abs() < 0.001);
    }
}
