fn main() {
    println!("{}", serve());
}

/// A tool an MCP server dispatches to through a procedural macro the
/// analysis does not run, as rmcp's #[tool_router] does.

fn discover() -> u32 {
    1
}

fn serve() -> u32 {
    0
}
