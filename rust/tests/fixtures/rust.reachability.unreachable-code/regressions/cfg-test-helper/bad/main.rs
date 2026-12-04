fn total(values: &[u32]) -> u32 {
    values.iter().sum()
}

/// Compiled into the product although only a test calls it.

fn sample() -> Vec<u32> {
    vec![1, 2, 3]
}

fn main() {
    println!("{}", total(&[4, 5]));
}

#[test]
fn totals_a_sample() {
    assert_eq!(total(&sample()), 6);
}
