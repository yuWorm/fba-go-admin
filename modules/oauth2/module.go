package oauth2

import (
	internaloauth2 "github.com/yuWorm/fba-go-admin/plugins/oauth2"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official OAuth2 plugin through the stable modules namespace.
func FBAPlugin() plugin.Module {
	return internaloauth2.FBAPlugin()
}
