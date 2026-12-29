// Numeric image code: index loops over several arrays, long stage signatures, and comparisons
// written as `!(x > 0.0)` on purpose so that NaN is rejected.
#![allow(
    clippy::needless_range_loop,
    clippy::too_many_arguments,
    clippy::type_complexity,
    clippy::neg_cmp_op_on_partial_ord,
    clippy::nonminimal_bool,
    clippy::comparison_chain
)]

pub mod calib;
pub mod color;
pub mod config;
pub mod darks;
pub mod doctor;
pub mod error;
pub mod framestore;
pub mod fits;
pub mod fitscards;
pub mod gaia_xp;
pub mod gpu;
pub mod image_io;
pub mod job;
pub mod measure;
pub mod models;
pub mod mosaic;
pub mod noise;
pub mod onnx;
pub mod paths;
pub mod profile;
pub mod register;
pub mod stack;
pub mod stars;
pub mod wcs;

#[cfg(test)]
mod tests;
