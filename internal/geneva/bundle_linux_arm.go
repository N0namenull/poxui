//go:build geneva_bundle

package geneva

import _ "embed"

//go:embed payload/arm/geneva
var payload []byte
