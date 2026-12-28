//! `eirin-stack doctor`: what this machine can run (GPU, ONNX Runtime backend, the BGE model,
//! the SPCC database, the Gaia XP cache), as text or as one JSON object for Eirin's Settings.

use serde::Serialize;

use crate::gaia_xp::Store;
use crate::gpu::probe_gpu;
use crate::models::{model_problem, SPEC_BGE};
use crate::paths::{bge_model_path, cache_dir, home_tilde, spcc_db_dir};

#[derive(Debug, Clone, Serialize)]
pub struct Check {
    pub name: String,
    pub status: String, // OK | WARN | FAIL
    pub detail: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct Report {
    pub version: String,
    /// The wgpu adapter used for stacking, e.g. "Vulkan (AMD Radeon RX 9070 XT)"; None = CPU.
    pub gpu: Option<String>,
    /// The ONNX Runtime execution providers this build tries, best first (just "CPU").
    pub onnx: Vec<String>,
    pub cache_dir: String,
    pub checks: Vec<Check>,
}

/// Where background extraction runs: always the CPU, with ONNX Runtime linked in (see
/// `onnx::build_session`). A list, so the report's shape can grow without breaking Eirin.
pub fn onnx_providers() -> Vec<String> {
    vec!["CPU".into()]
}

pub fn report() -> Report {
    let mut checks = Vec::new();
    let gpu = probe_gpu().map(|(name, backend)| format!("{backend} ({name})"));
    checks.push(match &gpu {
        Some(g) => Check { name: "gpu".into(), status: "OK".into(), detail: format!("wgpu {g}") },
        None => Check {
            name: "gpu".into(),
            status: "WARN".into(),
            detail: "no GPU adapter found through wgpu; stacking runs on the CPU".into(),
        },
    });

    let onnx = onnx_providers();
    let onnx_status = ("OK", format!("{} (built in)", onnx.join(" > ")));
    checks.push(Check { name: "onnx runtime".into(), status: onnx_status.0.into(), detail: onnx_status.1 });

    let bge = bge_model_path();
    checks.push(match model_problem(&bge, &SPEC_BGE, false) {
        None => Check {
            name: "bge model".into(),
            status: "OK".into(),
            detail: format!("v{} ({})", SPEC_BGE.version, home_tilde(&bge)),
        },
        Some(p) => Check {
            name: "bge model".into(),
            status: "WARN".into(),
            detail: format!("{p} (downloads on first use, or run `eirin-stack fetch`)"),
        },
    });

    let db = spcc_db_dir();
    checks.push(if db.join("osc_sensors").is_dir() && db.join("wb_refs").is_dir() {
        Check { name: "spcc database".into(), status: "OK".into(), detail: home_tilde(&db) }
    } else {
        Check {
            name: "spcc database".into(),
            status: "WARN".into(),
            detail: "not downloaded yet (downloads on first use, or run `eirin-stack fetch`)".into(),
        }
    });

    let store = Store::new(None);
    let (cov, files, bytes) = store.status();
    checks.push(Check {
        name: "gaia xp cache".into(),
        status: "OK".into(),
        detail: format!(
            "{cov} HEALPix level-8 pixels in {files} file(s) ({:.1} MB) in {}; more download as fields need them",
            bytes as f64 / 1e6,
            home_tilde(&store.root)
        ),
    });

    Report {
        version: env!("CARGO_PKG_VERSION").into(),
        gpu,
        onnx,
        cache_dir: home_tilde(&cache_dir()),
        checks,
    }
}

/// Print the report; returns the exit status (1 if a check failed).
pub fn run_doctor(json_out: bool) -> i32 {
    let r = report();
    if json_out {
        println!("{}", serde_json::to_string(&r).unwrap_or_default());
    } else {
        println!("eirin-stack {} ({} {})", r.version, std::env::consts::OS, std::env::consts::ARCH);
        for c in &r.checks {
            println!("[{:4}] {:<14} {}", c.status, c.name, c.detail);
        }
    }
    if r.checks.iter().any(|c| c.status == "FAIL") { 1 } else { 0 }
}
