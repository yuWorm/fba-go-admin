package task

import (
	internaltask "github.com/yuWorm/fba-go-admin/plugins/task"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official task plugin through the stable modules namespace.
func FBAPlugin() plugin.Module {
	return internaltask.FBAPlugin()
}
