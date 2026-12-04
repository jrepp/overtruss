use proc_macro::TokenStream;

/// Accepts `#[settings(..)]` on fields. The checker does not run procedural
/// macros, so the calls a real derive would generate are absent.
#[proc_macro_derive(Settings, attributes(settings))]
pub fn derive_settings(_input: TokenStream) -> TokenStream {
    TokenStream::new()
}

/// Accepts `#[error("..", args)]`, as thiserror does, and generates nothing.
#[proc_macro_derive(Error, attributes(error))]
pub fn derive_error(_input: TokenStream) -> TokenStream {
    TokenStream::new()
}

/// Stands in for a function-like macro such as `formatdoc!`: the real one
/// would format its arguments; this one expands to `0`.
#[proc_macro]
pub fn formatdoc(_input: TokenStream) -> TokenStream {
    "0".parse().unwrap()
}
