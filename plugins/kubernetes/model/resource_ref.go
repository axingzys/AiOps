package model

import (
	"strconv"
	"strings"
)

// ResourceRef identifies one incarnation of an object. UID is required when
// correlating graph nodes or applying a later action to a search result.
type ResourceRef struct {
	ClusterID       uint   `json:"clusterId"`
	APIGroup        string `json:"apiGroup"`
	Version         string `json:"version"`
	Resource        string `json:"resource"`
	Kind            string `json:"kind"`
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
}

func (r ResourceRef) Key() string {
	return strings.Join([]string{strconv.FormatUint(uint64(r.ClusterID), 10), r.APIGroup, r.Resource, r.Namespace, r.Name, r.UID}, "/")
}
