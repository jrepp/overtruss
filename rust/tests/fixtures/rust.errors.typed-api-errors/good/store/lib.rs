use std::error::Error;
use std::fmt;

#[derive(Debug)]
pub enum StoreError {
    Missing(String),
    NotANumber(String),
    Zero,
}

impl fmt::Display for StoreError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Missing(path) => write!(f, "missing: {path}"),
            Self::NotANumber(text) => write!(f, "not a number: {text}"),
            Self::Zero => f.write_str("zero"),
        }
    }
}

impl Error for StoreError {}

pub fn open(path: &str) -> Result<Vec<u8>, StoreError> {
    Err(StoreError::Missing(path.to_owned()))
}

pub fn parse(text: &str) -> Result<u32, StoreError> {
    text.parse()
        .map_err(|_| StoreError::NotANumber(text.to_owned()))
}

pub fn encode(value: u32) -> Result<Vec<u8>, StoreError> {
    Ok(value.to_le_bytes().to_vec())
}

pub fn name(id: u32) -> Result<&'static str, StoreError> {
    if id == 0 { Err(StoreError::Zero) } else { Ok("item") }
}

fn private(text: &str) -> Result<u32, String> {
    text.parse().map_err(|_| text.to_owned())
}

pub(crate) fn internal(text: &str) -> Result<u32, String> {
    private(text)
}
