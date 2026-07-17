package uploadfile

import (
	internaluploadfile "github.com/yuWorm/fba-go-admin/plugins/uploadfile"
	"github.com/yuWorm/fba-go/core/plugin"
)

// FBAPlugin exposes the official upload-file plugin through the stable modules namespace.
func FBAPlugin() plugin.Module {
	return internaluploadfile.FBAPlugin()
}
