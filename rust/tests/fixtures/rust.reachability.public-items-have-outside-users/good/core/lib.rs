pub fn total(values: &[u32]) -> u32 {
    values.iter().map(|value| scale(*value)).sum()
}

pub(crate) fn scale(value: u32) -> u32 {
    value * 2
}
