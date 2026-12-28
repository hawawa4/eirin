//go:build !unix

package siril

// lowerPriority does nothing where processes can't be reniced this way.
func lowerPriority(int) {}
