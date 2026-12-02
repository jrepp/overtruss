package total

import "fmt"

func ExampleSum() {
	fmt.Println(Sum([]int{1, 2}))
	fmt.Println(Sum([]int{4, 5}))
	// Output:
	// 3
	// 9
}
