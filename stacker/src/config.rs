//! Small shared settings: the master-dark library layout and the SPCC narrowband parser.
//! (Derived from darkroom's config module; the darkroom.toml machinery is not used here.)

use crate::error::{Result, StageError};

/// How a master-dark library names its files. The default is the Seestar's layout:
///   <library>/<exposure>s/MasterDark_<nframes>_<exposure>s_<temp>C_<YYYYMMDD-HHMMSS>.fit
#[derive(Debug, Clone)]
pub struct CameraMeta {
    pub darks_glob: String,
    pub darks_filename: String,
}

impl Default for CameraMeta {
    fn default() -> Self {
        Self {
            darks_glob: "MasterDark_*.fit".to_string(),
            darks_filename: r"MasterDark_(?P<nframes>\d+)_(?P<exposure>\d+(?:\.\d+)?)s_(?P<temp>-?\d+(?:\.\d+)?)C_(?P<date>\d{8}-\d{6})\.fit".to_string(),
        }
    }
}

pub fn parse_narrowband(value: &str) -> Result<Option<[(f64, f64); 3]>> {
    let t = value.trim();
    if t.is_empty() || t.eq_ignore_ascii_case("none") {
        return Ok(None);
    }
    let bad = || {
        StageError::new(format!(
            "narrowband should be \"none\" or three \"wavelength/bandwidth\" pairs in nm for R, G and B, like \"656.28/12,500.7/12,500.7/12\"; got {value:?}"
        ))
    };
    let parts: Vec<&str> = t.split(',').map(|s| s.trim()).collect();
    if parts.len() != 3 {
        return Err(bad());
    }
    let mut out = [(0.0, 0.0); 3];
    for (i, p) in parts.iter().enumerate() {
        let pair: Vec<&str> = p.split('/').collect();
        if pair.len() != 2 {
            return Err(bad());
        }
        let wl: f64 = pair[0].trim().parse().map_err(|_| bad())?;
        let bw: f64 = pair[1].trim().parse().map_err(|_| bad())?;
        if !(300.0..=1100.0).contains(&wl) || !(bw > 0.0 && bw <= 200.0) {
            return Err(StageError::new(format!(
                "narrowband: {p:?} should be a wavelength of 300 to 1100 nm and a bandwidth of 0 to 200 nm"
            )));
        }
        out[i] = (wl, bw);
    }
    Ok(Some(out))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parse_narrowband_works() {
        assert_eq!(parse_narrowband("none").unwrap(), None);
        let nb = parse_narrowband("656.28/12,500.7/12,500.7/12").unwrap().unwrap();
        assert_eq!(nb[0], (656.28, 12.0));
        assert_eq!(nb[1], (500.7, 12.0));
        assert!(parse_narrowband("656/12").is_err());
    }

    #[test]
    fn default_dark_filename_is_a_valid_regex() {
        regex::Regex::new(&CameraMeta::default().darks_filename).unwrap();
    }
}
