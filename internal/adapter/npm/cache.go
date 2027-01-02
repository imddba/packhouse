package npm

import (
	"strings"

	"example.com/packhouse/internal/model"
)

func (a *Adapter) CachedCoordinates(p string) (model.Coordinates, bool) {
	route, err := ParseRoute(p)
	if err != nil || route.Kind != KindTarball {
		return model.Coordinates{}, false
	}
	version, ok := strings.CutPrefix(route.File, route.Name.Base+"-")
	version, tgz := strings.CutSuffix(version, ".tgz")
	if !ok || !tgz || version == "" {
		return model.Coordinates{}, false
	}
	return model.Coordinates{Package: route.Name.Full, Namespace: route.Name.Scope, Version: version, Metadata: []byte("{}")}, true
}
