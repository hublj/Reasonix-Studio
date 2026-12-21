package boot

import (
	"reasonix/internal/base/netclient"
	"reasonix/internal/contract/config"
	"reasonix/internal/contract/tool"
	"reasonix/internal/tools/imagegen"
	"slices"
)

// addImageGen registers the host-side image tool. It reads the routed endpoint,
// model and stored key at call time, so a settings change needs no rebuild.
func addImageGen(reg *tool.Registry, cfg *config.Config, proxy netclient.ProxySpec, root string) {
	if len(cfg.Tools.Enabled) > 0 && !slices.Contains(cfg.Tools.Enabled, imagegen.ToolName) {
		return
	}
	reg.Add(imagegen.NewTool(root, imagegen.NewService(proxy)))
}
