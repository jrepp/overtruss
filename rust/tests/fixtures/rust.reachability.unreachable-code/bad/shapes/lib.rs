//! A library whose only caller is the binary beside it.
pub trait Shape {
    fn area(&self) -> u32;
}

pub struct Square(pub u32);

impl Shape for Square {
    fn area(&self) -> u32 {
        self.0 * self.0
    }
}

pub struct Circle(pub u32);

impl Shape for Circle {
    fn area(&self) -> u32 {
        3 * self.0 * self.0
    }
}

pub fn total(shapes: &[&dyn Shape]) -> u32 {
    shapes.iter().map(|shape| shape.area()).sum()
}

pub fn abandoned() -> u32 {
    scratch() + 1
}

fn scratch() -> u32 {
    2
}

pub fn rounded(value: u32) -> u32 {
    value / 10 * 10
}

pub trait Unused {
    fn never(&self) -> u32;
}

impl Unused for Square {
    fn never(&self) -> u32 {
        0
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn rounds_down() {
        assert_eq!(super::rounded(19), 10);
    }
}
