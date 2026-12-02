// Package bad returns nothing in particular from a long function.
package bad

// Sum is long enough that a reader cannot see what its bare return returns.
func Sum(values []int) (sum int, err error) {
	if len(values) == 0 {
		return
	}
	sum += values[0%len(values)]
	sum += values[1%len(values)]
	sum += values[2%len(values)]
	sum += values[3%len(values)]
	sum += values[4%len(values)]
	sum += values[5%len(values)]
	sum += values[6%len(values)]
	sum += values[7%len(values)]
	sum += values[8%len(values)]
	sum += values[9%len(values)]
	sum += values[10%len(values)]
	sum += values[11%len(values)]
	sum += values[12%len(values)]
	sum += values[13%len(values)]
	sum += values[14%len(values)]
	sum += values[15%len(values)]
	sum += values[16%len(values)]
	sum += values[17%len(values)]
	sum += values[18%len(values)]
	sum += values[19%len(values)]
	sum += values[20%len(values)]
	sum += values[21%len(values)]
	sum += values[22%len(values)]
	sum += values[23%len(values)]
	sum += values[24%len(values)]
	sum += values[25%len(values)]
	sum += values[26%len(values)]
	sum += values[27%len(values)]
	sum += values[28%len(values)]
	sum += values[29%len(values)]
	sum += values[30%len(values)]
	sum += values[31%len(values)]
	sum += values[32%len(values)]
	sum += values[33%len(values)]
	return
}
