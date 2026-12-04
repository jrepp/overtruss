use std::error::Error;

pub fn open(path: &str) -> Result<Vec<u8>, Box<dyn Error>> {
    Err(path.into())
}

pub fn parse(text: &str) -> Result<u32, String> {
    text.parse().map_err(|_| format!("not a number: {text}"))
}

pub fn encode(value: u32) -> Result<Vec<u8>, Box<dyn Error + Send + Sync>> {
    Ok(value.to_le_bytes().to_vec())
}

pub fn name(id: u32) -> Result<&'static str, &'static str> {
    if id == 0 { Err("zero") } else { Ok("item") }
}

fn private(text: &str) -> Result<u32, String> {
    text.parse().map_err(|_| text.to_owned())
}

pub(crate) fn internal(text: &str) -> Result<u32, String> {
    private(text)
}
