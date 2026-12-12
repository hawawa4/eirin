//! Optional timing counters for finding slow steps, on when EIRIN_STACK_PROFILE=1.
//!
//! Each counter adds up the time spent in one step across all threads, so a step that runs
//! on 16 threads at once can add up to 16 s per second of wall time.

use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::OnceLock;
use std::time::Instant;

pub struct Counter {
    pub name: &'static str,
    ns: AtomicU64,
    calls: AtomicU64,
}

impl Counter {
    pub const fn new(name: &'static str) -> Self {
        Self { name, ns: AtomicU64::new(0), calls: AtomicU64::new(0) }
    }
    pub fn add(&self, t: Instant) {
        self.ns.fetch_add(t.elapsed().as_nanos() as u64, Ordering::Relaxed);
        self.calls.fetch_add(1, Ordering::Relaxed);
    }
    fn take(&self) -> (f64, u64) {
        let ns = self.ns.swap(0, Ordering::Relaxed);
        (ns as f64 / 1e9, self.calls.swap(0, Ordering::Relaxed))
    }
}

pub fn on() -> bool {
    static ON: OnceLock<bool> = OnceLock::new();
    *ON.get_or_init(|| std::env::var("EIRIN_STACK_PROFILE").is_ok_and(|v| v.trim() == "1"))
}

/// Runs `f`, adding its time to `c` when profiling is on.
#[inline]
pub fn time<T>(c: &Counter, f: impl FnOnce() -> T) -> T {
    if !on() {
        return f();
    }
    let t = Instant::now();
    let r = f();
    c.add(t);
    r
}

pub static P1_READ: Counter = Counter::new("pass 1: read FITS");
pub static P1_DECODE: Counter = Counter::new("pass 1: decode");
pub static P1_CALIB: Counter = Counter::new("pass 1: calibrate");
pub static P1_BLOCKS: Counter = Counter::new("pass 1: blocks (all but stars)");
pub static P1_STARS: Counter = Counter::new("pass 1: stars and stats");
pub static P1_PACK: Counter = Counter::new("pass 1: pack f16");
pub static P1_SPILL: Counter = Counter::new("pass 1: temp file write");
pub static RS_READ: Counter = Counter::new("stack: read sub rows");
pub static RS_CALIB: Counter = Counter::new("stack: calibrate rows");
pub static RS_PACK: Counter = Counter::new("stack: pack rows f16");
pub static ST_FILL: Counter = Counter::new("stack: fill GPU upload (wall)");
pub static ST_ENCODE: Counter = Counter::new("stack: encode+submit (wall)");
pub static ST_WAIT: Counter = Counter::new("stack: wait for readback (wall)");
pub static ST_GPU_DEBAYER: Counter = Counter::new("gpu: debayer");
pub static ST_GPU_WARP: Counter = Counter::new("gpu: warp");
pub static ST_GPU_STACK: Counter = Counter::new("gpu: winsorized stack");

/// Adds GPU time measured by timestamp queries.
pub fn add_secs(c: &Counter, secs: f64) {
    c.ns.fetch_add((secs * 1e9) as u64, Ordering::Relaxed);
    c.calls.fetch_add(1, Ordering::Relaxed);
}

/// Logs and resets every counter that ran.
pub fn report(mut log: impl FnMut(&str)) {
    if !on() {
        return;
    }
    for c in [
        &P1_READ, &P1_DECODE, &P1_CALIB, &P1_BLOCKS, &P1_STARS, &P1_PACK, &P1_SPILL, &RS_READ, &RS_CALIB, &RS_PACK,
        &ST_FILL, &ST_ENCODE, &ST_WAIT, &ST_GPU_DEBAYER, &ST_GPU_WARP, &ST_GPU_STACK,
    ] {
        let (s, n) = c.take();
        if n > 0 {
            log(&format!("profile: {:<32} {:8.2} s in {n} calls", c.name, s));
        }
    }
}
