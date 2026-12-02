// Package worker starts a goroutine nobody can stop.
package worker

// Start launches the loop and forgets it.
func Start(loop func()) {
	go loop()
}
