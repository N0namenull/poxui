//go:build geneva_bundle

package geneva

import _ "embed"

//go:embed payload/amd64/geneva
var payload []byte
