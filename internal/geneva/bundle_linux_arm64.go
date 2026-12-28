//go:build geneva_bundle

package geneva

import _ "embed"

//go:embed payload/arm64/geneva
var payload []byte
