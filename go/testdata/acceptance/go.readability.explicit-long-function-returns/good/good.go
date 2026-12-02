// Package good returns explicit values.
package good

// Sum adds the values.
func Sum(values []int) (int, error) {
	sum := 0
	for _, v := range values {
		sum += v
	}
	return sum, nil
}
