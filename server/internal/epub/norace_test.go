//go:build !race

package epub

import "time"

// S-14 asks for an answer within 10 s.
const deadline = 10 * time.Second
