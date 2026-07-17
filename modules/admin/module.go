package admin

import (
	internaladmin "github.com/yuWorm/fba-go-admin/internal/app/admin"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official admin module without exposing its internal implementation packages.
func FBAPlugin() plugin.Module {
	return internaladmin.FBAPlugin()
}
