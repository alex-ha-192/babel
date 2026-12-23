//go:build race

package epub

import "time"

// The race detector makes unpacking many times slower; this is the product's
// own limit.
const deadline = 60 * time.Second
