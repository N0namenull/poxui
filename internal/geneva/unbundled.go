//go:build !linux || !geneva_bundle

package geneva

// Demo and validation builds have no executable payload.
var payload []byte
