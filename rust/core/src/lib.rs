//! The shared domain model of the native checkers: the truss catalog trait,
//! the shrink-only ratchet baselines, the `truss-result/v1` artifact and the
//! `overtruss/map/v1` bundle. Their shapes are fixed by the schemas under
//! `truss/schema/`; every producer serializes exactly those, so the gate,
//! the planner and the pages read every language's findings unchanged.

pub mod baseline;
pub mod catalog;
pub mod cli;
pub mod map;
pub mod result;
pub mod run;
