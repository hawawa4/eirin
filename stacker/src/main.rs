use std::path::PathBuf;

use clap::{Parser, Subcommand};

/// Eirin's stacker: stack, crop, background extraction and colour calibration of one-shot-colour
/// subs on the GPU. Eirin runs it with a JSON job; see src/job.rs for the contract.
#[derive(Parser)]
#[command(name = "eirin-stack", version)]
struct Cli {
    #[command(subcommand)]
    cmd: Cmd,
}

#[derive(Subcommand)]
enum Cmd {
    /// Run a job: JSON spec in, JSON-lines events on stdout
    Job {
        #[arg(long)]
        spec: PathBuf,
    },
    /// Measure subs as the frame filters do (FWHM, roundness, background, stars), without stacking
    Measure {
        #[arg(long)]
        spec: PathBuf,
    },
    /// Show what this machine can run (GPU, ONNX backend, models, caches)
    Doctor {
        #[arg(long)]
        json: bool,
    },
    /// Download the background-extraction model and the SPCC database ahead of time
    Fetch,
}

fn run() -> i32 {
    let cli = Cli::parse();
    match cli.cmd {
        Cmd::Job { spec } => eirin_stack::job::run_job_file(&spec),
        Cmd::Measure { spec } => eirin_stack::measure::run_measure_file(&spec),
        Cmd::Doctor { json } => eirin_stack::doctor::run_doctor(json),
        Cmd::Fetch => {
            let log = |m: &str| eprintln!("{m}");
            let res = eirin_stack::models::fetch_bge_model(log)
                .and_then(|_| eirin_stack::models::ensure_spcc_db(log));
            match res {
                Ok(_) => 0,
                Err(e) => {
                    eprintln!("error: {e}");
                    1
                }
            }
        }
    }
}

fn main() {
    // Windows gives the main thread a 1 MB stack, against 8 MB on macOS and Linux: run on a
    // thread with the same 8 MB everywhere.
    let worker = std::thread::Builder::new()
        .name("eirin-stack".into())
        .stack_size(8 << 20)
        .spawn(run)
        .expect("failed to start the main thread");
    let code = worker.join().unwrap_or(101);
    std::process::exit(code);
}
