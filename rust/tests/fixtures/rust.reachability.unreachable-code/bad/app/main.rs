fn main() {
    let square = shapes::Square(2);
    println!("{}", shapes::total(&[&square]));
}
