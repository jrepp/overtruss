fn total(values: &[u32]) -> u32 {
    values.iter().sum()
}

/// Compiled only for tests, so it is not product code.
#[cfg(test)]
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
