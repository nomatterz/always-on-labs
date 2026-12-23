package store

import (
	"regexp"
	"strings"
)

// Resource identifies a Kubernetes object across clusters.
type Resource struct {
	Cluster, Namespace, Kind, Name string
}

// String returns the full name of res.
func (res Resource) String() string {
	return res.Cluster + "/" + res.Namespace + "/" + res.Kind + "/" + res.Name
}

// replica matches the end of a pod name that differs between copies of a pod: the
// number from a StatefulSet, or the five characters that Kubernetes generates. For a
// CronJob, the time of the run comes before them, and is also at the end of the name of its Job.
var (
	replica = regexp.MustCompile(`(-\d{8,})?-(\d+|[bcdfghjklmnpqrstvwxz2456789]{5})$`)
	cronRun = regexp.MustCompile(`-\d{8,}$`)
)

// Group returns res with a name that all copies of the same pod share, and all runs
// of the same CronJob. Other kinds are a group of their own.
//
// shortcut: guessed from the name, which works for pods that are gone too; look up the
// owner references if names are ever guessed wrong.
func (res Resource) Group() Resource {
	switch res.Kind {
	case "Pod":
		res.Name = replica.ReplaceAllString(res.Name, "-*")
	case "Job":
		res.Name = cronRun.ReplaceAllString(res.Name, "-*")
	}
	return res
}

// template matches what a Deployment adds to the name for each version of its pods.
var template = regexp.MustCompile(`-[bcdfghjklmnpqrstvwxz2456789]{8,10}$`)

// Workload returns the name that the pods of all versions of a workload share.
func (res Resource) Workload() string {
	name := strings.TrimSuffix(res.Group().Name, "-*")
	if res.Kind == "Pod" {
		name = template.ReplaceAllString(name, "")
	}
	return name
}
