//go:build geneva_bundle

package geneva

import _ "embed"

//go:embed payload/mipsle/geneva
var payload []byte
