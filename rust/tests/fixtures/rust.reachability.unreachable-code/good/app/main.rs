fn main() {
    let square = shapes::Square(2);
    println!("{square} {}", shapes::total(&[&square]) + (shapes::ROUNDING)(4));
}
