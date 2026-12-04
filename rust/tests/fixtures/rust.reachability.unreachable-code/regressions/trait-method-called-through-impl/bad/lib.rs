//! A private trait whose callers reach the method through the
//! implementations a `macro_rules!` macro writes, as itoa does.
trait Digits {
    fn count(self) -> u8;
}

macro_rules! impl_digits {
    ($($t:ty => $n:expr),*) => {
        $(impl Digits for $t {
            fn count(self) -> u8 {
                $n
            }
        })*
    };
}

impl_digits!(u8 => 3, u16 => 5, u32 => 10);

pub fn width(value: u8) -> u8 {
    Digits::count(value)
}

pub fn wide(value: u16) -> u8 {
    value.count()
}
