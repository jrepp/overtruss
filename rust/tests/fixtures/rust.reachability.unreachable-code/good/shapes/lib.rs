//! Every function is reached from the binary; test helpers stay in tests.
use std::fmt;

pub trait Shape {
    fn area(&self) -> u32;
}

pub struct Square(pub u32);

impl Shape for Square {
    fn area(&self) -> u32 {
        self.0 * self.0
    }
}

impl fmt::Display for Square {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "square {}", side(self))
    }
}

fn side(square: &Square) -> u32 {
    square.0
}

pub fn total(shapes: &[&dyn Shape]) -> u32 {
    shapes.iter().map(|shape| shape.area()).sum()
}

pub fn rounded(value: u32) -> u32 {
    value / 10 * 10
}

pub static ROUNDING: fn(u32) -> u32 = rounded;

#[cfg(test)]
mod tests {
    fn sample() -> super::Square {
        super::Square(2)
    }

    #[test]
    fn totals_one_square() {
        assert_eq!(super::total(&[&sample()]), 4);
    }
}
