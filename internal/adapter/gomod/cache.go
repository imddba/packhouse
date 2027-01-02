package gomod

import (
	"encoding/json"

	"example.com/packhouse/internal/model"
)

func (a *Adapter) CachedCoordinates(p string) (model.Coordinates, bool) {
	gp, err := Parse(p)
	if err != nil || (gp.Kind != KindMod && gp.Kind != KindZip) || !gp.Canonical() {
		return model.Coordinates{}, false
	}
	meta, _ := json.Marshal(map[string]string{"module": gp.Module})
	return model.Coordinates{Package: gp.Module, Version: gp.Version, Metadata: meta}, true
}
