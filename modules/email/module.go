package email

import (
	internalemail "github.com/yuWorm/fba-go-admin/plugins/email"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official email plugin through the stable modules namespace.
func FBAPlugin() plugin.Module {
	return internalemail.FBAPlugin()
}
