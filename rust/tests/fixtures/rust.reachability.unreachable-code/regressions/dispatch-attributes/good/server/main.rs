use rmcp_stub::{tool, tool_router};

struct Toolkit;

#[tool_router]
impl Toolkit {
    #[tool(description = "Search items")]
    fn search(&self) -> u32 {
        helper()
    }
}

fn helper() -> u32 {
    1
}

fn main() {
    let _ = Toolkit;
}
