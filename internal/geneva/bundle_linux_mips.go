//go:build geneva_bundle

package geneva

import _ "embed"

//go:embed payload/mips/geneva
var payload []byte
