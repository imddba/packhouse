package maven

import (
	"encoding/json"

	"example.com/packhouse/internal/model"
)

func (a *Adapter) CachedCoordinates(p string) (model.Coordinates, bool) {
	mp, err := Parse(p)
	if err != nil || mp.Kind != KindArtifact {
		return model.Coordinates{}, false
	}
	meta, _ := json.Marshal(map[string]string{"group_id": mp.Coord.GroupID, "artifact_id": mp.Coord.ArtifactID})
	return model.Coordinates{Package: mp.Coord.PackageName(), Namespace: mp.Coord.GroupID, Version: mp.Coord.Version, Metadata: meta}, true
}
