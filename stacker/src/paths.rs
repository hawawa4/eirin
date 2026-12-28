//! Platform paths, atomic temp files, logging, and subprocess helpers.

use std::env;
use std::fs::{self, File};
use std::io::Write;
use std::path::{Path, PathBuf};

use crate::error::{Result, StageError};

pub fn expand_tilde(p: &Path) -> PathBuf {
    let s = p.to_string_lossy();
    if s == "~" {
        return dirs::home_dir().unwrap_or_else(|| p.to_path_buf());
    }
    if let Some(rest) = s.strip_prefix("~/").or_else(|| s.strip_prefix("~\\")) {
        if let Some(home) = dirs::home_dir() {
            return home.join(rest);
        }
    }
    p.to_path_buf()
}

pub fn expand_str(s: &str) -> PathBuf {
    expand_tilde(Path::new(s))
}

/// Resolve a path like Python's `Path(p).expanduser().resolve()` even if the leaf doesn't exist yet.
pub fn resolve_path(p: &Path) -> PathBuf {
    let expanded = expand_tilde(p);
    if let Ok(canon) = fs::canonicalize(&expanded) {
        return canon;
    }
    let abs = if expanded.is_absolute() {
        expanded
    } else {
        env::current_dir()
            .unwrap_or_else(|_| PathBuf::from("."))
            .join(expanded)
    };
    // Canonicalize the deepest existing ancestor and re-append remaining components.
    let mut tail = Vec::new();
    let mut cur = abs.as_path();
    while !cur.exists() {
        if let Some(name) = cur.file_name() {
            tail.push(name.to_os_string());
        } else {
            break;
        }
        if let Some(parent) = cur.parent() {
            cur = parent;
        } else {
            break;
        }
    }
    let mut base = fs::canonicalize(cur).unwrap_or_else(|_| cur.to_path_buf());
    for part in tail.into_iter().rev() {
        base.push(part);
    }
    base
}

/// Replace the user's home directory prefix with `~` for privacy-safe diagnostic output.
pub fn home_tilde(p: &Path) -> String {
    if let Some(home) = dirs::home_dir() {
        if let Ok(rel) = p.strip_prefix(&home) {
            if rel.as_os_str().is_empty() {
                return "~".to_string();
            }
            return format!("~/{}", rel.display());
        }
    }
    p.display().to_string()
}

pub fn default_cache_dir() -> PathBuf {
    #[cfg(target_os = "macos")]
    {
        if let Some(home) = dirs::home_dir() {
            return home.join("Library/Caches/eirin-stack");
        }
    }
    #[cfg(target_os = "windows")]
    {
        if let Some(local) = dirs::cache_dir() {
            return local.join("eirin-stack");
        }
    }
    if let Ok(xdg) = env::var("XDG_CACHE_HOME") {
        let p = expand_str(&xdg);
        if p.is_absolute() {
            return p.join("eirin-stack");
        }
    }
    dirs::cache_dir()
        .unwrap_or_else(|| PathBuf::from(".cache"))
        .join("eirin-stack")
}

pub fn cache_dir() -> PathBuf {
    if let Ok(v) = env::var("EIRIN_STACK_CACHE") {
        if !v.trim().is_empty() {
            return expand_str(v.trim());
        }
    }
    default_cache_dir()
}

/// Platform GraXpert model folder (checked as fallback so existing GraXpert downloads are reused).
pub fn legacy_graxpert_data_dir() -> PathBuf {
    #[cfg(target_os = "macos")]
    {
        if let Some(home) = dirs::home_dir() {
            return home.join("Library/Application Support/GraXpert");
        }
    }
    #[cfg(target_os = "windows")]
    {
        if let Some(data) = dirs::data_local_dir() {
            return data.join("GraXpert");
        }
    }
    if let Ok(xdg) = env::var("XDG_DATA_HOME") {
        let p = expand_str(&xdg);
        if p.is_absolute() {
            return p.join("GraXpert");
        }
    }
    dirs::data_dir()
        .unwrap_or_else(|| PathBuf::from(".local/share"))
        .join("GraXpert")
}

/// The model cache directory (`<cache>/models`).
pub fn models_dir() -> PathBuf {
    cache_dir().join("models")
}

/// Resolve a model path: env var > own cache > an existing GraXpert install's copy > own cache destination.
fn resolve_model(env_var: &str, darkroom_rel: &str, legacy_rel: &str) -> PathBuf {
    if let Ok(v) = env::var(env_var) {
        if !v.trim().is_empty() {
            return expand_str(v.trim());
        }
    }
    let own = models_dir().join(darkroom_rel);
    if own.is_file() {
        return own;
    }
    let legacy = legacy_graxpert_data_dir().join(legacy_rel);
    if legacy.is_file() {
        return legacy;
    }
    own
}

pub fn bge_model_path() -> PathBuf {
    resolve_model(
        "EIRIN_STACK_BGE_MODEL",
        "bge-ai-models/1.0.1/model.onnx",
        "bge-ai-models/1.0.1/model.onnx",
    )
}

pub fn spcc_db_dir() -> PathBuf {
    if let Ok(v) = env::var("EIRIN_STACK_SPCC_DB") {
        if !v.trim().is_empty() {
            return expand_str(v.trim());
        }
    }
    let own = cache_dir().join("siril-spcc-database");
    if own.join("osc_sensors").is_dir() && own.join("wb_refs").is_dir() {
        return own;
    }
    // Check existing Siril installs so users who already have it don't even need a download.
    let mut candidates = Vec::new();
    #[cfg(target_os = "macos")]
    if let Some(home) = dirs::home_dir() {
        candidates.push(home.join("Library/Application Support/org.siril.Siril/siril-spcc-database"));
    }
    #[cfg(target_os = "windows")]
    if let Some(data) = dirs::data_local_dir() {
        candidates.push(data.join("siril/siril-spcc-database"));
    }
    if let Some(data) = dirs::data_dir() {
        candidates.push(data.join("siril/siril-spcc-database"));
        // Where Siril itself keeps the database it syncs (GLib's user data dir).
        candidates.push(data.join("siril-spcc-database"));
    }
    if let Some(data) = dirs::data_local_dir() {
        candidates.push(data.join("siril-spcc-database"));
    }
    candidates.push(PathBuf::from("/usr/share/siril/siril-spcc-database"));
    for c in candidates {
        if c.join("osc_sensors").is_dir() && c.join("wb_refs").is_dir() {
            return c;
        }
    }
    own
}

pub fn logs_dir(work: &Path) -> Result<PathBuf> {
    let d = work.join("logs");
    fs::create_dir_all(&d)?;
    Ok(d)
}

pub fn require_file(p: &Path, what: &str) -> Result<PathBuf> {
    if !p.is_file() {
        return Err(StageError::new(format!("missing {what}: {}", p.display())));
    }
    Ok(p.to_path_buf())
}

pub fn temp_beside(dst: &Path) -> PathBuf {
    let parent = dst.parent().unwrap_or_else(|| Path::new("."));
    let name = dst
        .file_name()
        .map(|s| s.to_string_lossy().into_owned())
        .unwrap_or_else(|| "tmp".to_string());
    let pid = std::process::id();
    let rnd: u32 = rand::random();
    parent.join(format!(".{name}.{pid}.{rnd:08x}.tmp"))
}

/// Write bytes atomically via a unique temp file next to `dst`, preserving normal umask permissions.
pub fn write_bytes_atomic(dst: &Path, data: &[u8]) -> Result<()> {
    if let Some(parent) = dst.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)?;
        }
    }
    let tmp = temp_beside(dst);
    let res = (|| -> Result<()> {
        let mut f = File::create(&tmp)?;
        f.write_all(data)?;
        f.flush()?;
        Ok(())
    })();
    if let Err(e) = res {
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    if let Err(e) = fs::rename(&tmp, dst) {
        let _ = fs::remove_file(&tmp);
        return Err(StageError::new(format!(
            "cannot move {} into place at {}: {e}",
            tmp.display(),
            dst.display()
        )));
    }
    Ok(())
}
