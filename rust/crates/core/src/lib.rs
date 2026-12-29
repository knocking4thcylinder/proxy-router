//! Core domain for the Rust port of proxy-router.
//!
//! This crate is deliberately UI- and process-agnostic: it owns the
//! user-editable configuration, the routing rules, the CLI-managed state,
//! share-link/subscription decoding, and the translation into an Xray
//! JSON config. The CLI and the GPUI app both build on it.

pub mod config;
pub mod country;
pub mod model;
pub mod paths;
pub mod rules;
pub mod share;
pub mod state;
pub mod status;
pub mod subscription;
pub mod xray;

pub use config::Config;
pub use model::{Duration, Range, StringList};
pub use rules::Rules;
pub use share::{Pool, Server};
pub use state::{Entry, Selection, State, Subscription};

/// The version reported by the CLI and the app.
pub const VERSION: &str = env!("CARGO_PKG_VERSION");
