// Package lookup reads facts about the object of a warning event in Kubernetes.
package lookup

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
)

// State is what Kubernetes knows about an object.
type State string

const (
	Unknown State = "" // it does not say, or it ended with a failure and will not recover
	Gone    State = "gone"
	Healthy State = "healthy"
	Broken  State = "broken"
)

type status struct {
	Phase      string
	Conditions []metav1.Condition

	// Pods that are wanted and ready. Some kinds have no conditions, only these.
	Wanted                     *int `json:"-"` // nil if it has no pods
	ReadyReplicas, NumberReady int
	DesiredNumberScheduled     *int
}

// StateOf returns the state of an object of any kind, according to its status.
func StateOf(ctx context.Context, client kubernetes.Interface, apiVersion, kind, namespace, name string) (State, error) {
	_, s, err := get(ctx, client, apiVersion, kind, namespace, name)
	if apierrors.IsNotFound(err) {
		return Gone, nil
	}
	if err != nil {
		return Unknown, err
	}
	has := func(condition string) bool {
		return slices.ContainsFunc(s.Conditions, func(c metav1.Condition) bool { return c.Type == condition && c.Status == metav1.ConditionTrue })
	}
	switch {
	case s.Phase == "Failed" || has("Failed"):
		return Unknown, nil
	case s.Phase == "Succeeded" || has("Complete"):
		return Healthy, nil
	case s.badPhase() || slices.ContainsFunc(s.Conditions, func(c metav1.Condition) bool {
		return bad(c) && c.Type != "ScalingLimited" // normal for an autoscaler at its minimum
	}):
		return Broken, nil
	case len(s.Conditions) > 0 || s.Phase == "Bound":
		return Healthy, nil
	case s.Wanted != nil && s.ReadyReplicas+s.NumberReady >= *s.Wanted:
		return Healthy, nil
	case s.Wanted != nil:
		return Broken, nil
	}
	return Unknown, nil
}

// get reads an object of any kind. The error is only NotFound if the object is missing,
// not if the API server does not know the kind.
//
// shortcut: the path is guessed from the kind, which is right for all built-in kinds that
// have warnings; ask the discovery API once a custom resource with an odd plural matters.
func get(ctx context.Context, client kubernetes.Interface, apiVersion, kind, namespace, name string) (raw []byte, s status, err error) {
	gv, err := schema.ParseGroupVersion(cmp.Or(apiVersion, "v1"))
	if err != nil {
		return nil, s, err
	}
	root := "/apis/" + gv.String()
	if gv.Group == "" {
		root = "/api/" + gv.Version
	}
	plural, _ := meta.UnsafeGuessKindToResource(gv.WithKind(kind))
	result := client.Discovery().RESTClient().Get().AbsPath(root).NamespaceIfScoped(namespace, namespace != "").Resource(plural.Resource).Name(name).Do(ctx)
	raw, _ = result.Raw()
	err = result.Error() // unlike that of Raw, it has the reason
	if apierrors.HasStatusCause(err, metav1.CauseTypeUnexpectedServerResponse) {
		return nil, s, fmt.Errorf("unknown kind %s in %s: %v", kind, gv, err)
	}
	if err != nil {
		return nil, s, err
	}
	var object struct {
		Spec   struct{ Replicas *int }
		Status status
	}
	err = json.Unmarshal(raw, &object)
	object.Status.Wanted = cmp.Or(object.Spec.Replicas, object.Status.DesiredNumberScheduled) // the latter is of a DaemonSet
	return raw, object.Status, err
}

func (s status) badPhase() bool {
	return s.Phase == "Pending" || s.Phase == "Failed" || s.Phase == "Lost"
}

// bad reports whether c names a problem. Pods also have ContainersReady, which repeats Ready.
func bad(c metav1.Condition) bool {
	return (c.Status == metav1.ConditionTrue) == badIfTrue.MatchString(c.Type) && c.Type != "ContainersReady"
}

// Object says what is wrong with an object of any kind, according to its status, or that
// it is gone.
func Object(ctx context.Context, client kubernetes.Interface, apiVersion, kind, namespace, name string) ([]string, error) {
	raw, s, err := get(ctx, client, apiVersion, kind, namespace, name)
	if apierrors.IsNotFound(err) {
		return []string{kind + " " + name + " no longer exists"}, nil
	}
	if err != nil {
		return nil, err
	}
	var lines []string
	if s.badPhase() {
		lines = append(lines, kind+" "+name+" is "+s.Phase)
	}
	for _, c := range s.Conditions {
		if bad(c) {
			lines = append(lines, strings.Join(strings.Fields(fmt.Sprintf("%s %s has %s=%s: %s %s", kind, name, c.Type, c.Status, c.Reason, c.Message)), " "))
		}
	}
	if kind == "Pod" {
		var pod corev1.Pod
		if err := json.Unmarshal(raw, &pod); err != nil {
			return nil, err
		}
		lines = append(lines, stopped(pod)...)
	}
	return lines, nil
}

// badIfTrue matches the conditions that name a problem, such as MemoryPressure. The
// others, such as Ready, name what should be the case.
var badIfTrue = regexp.MustCompile(`Pressure|Fail|Unavailable|Limited|Suspended|DisruptionTarget|Pending|Resizing|Terminating|Degraded|Stalled|Error|Problem`)

// stopped says what the failed containers of a pod run and how they stopped, or why
// they cannot start.
func stopped(pod corev1.Pod) []string {
	why := map[string]string{}
	for _, s := range append(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses...) {
		if t := cmp.Or(s.State.Terminated, s.LastTerminationState.Terminated); t != nil && t.ExitCode != 0 {
			why[s.Name] = fmt.Sprintf("%s, exit code %d", t.Reason, t.ExitCode)
		} else if w := s.State.Waiting; w != nil && w.Reason != "ContainerCreating" && w.Reason != "PodInitializing" {
			why[s.Name] = w.Reason
		}
	}
	var lines []string
	for _, c := range append(pod.Spec.InitContainers, pod.Spec.Containers...) {
		if why[c.Name] != "" {
			lines = append(lines, container(c)+", stopped: "+why[c.Name])
		}
	}
	return lines
}

// Deployment says what the current version of a Deployment runs, since when, and what
// the version before ran. It returns nothing if there is no such Deployment.
//
// shortcut: Deployments only; read ControllerRevisions once changes of StatefulSets matter.
func Deployment(ctx context.Context, client kubernetes.Interface, namespace, name string) ([]string, error) {
	d, err := client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := client.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{LabelSelector: metav1.FormatLabelSelector(d.Spec.Selector)})
	if err != nil {
		return nil, err
	}
	versions := slices.DeleteFunc(list.Items, func(r appsv1.ReplicaSet) bool { return !metav1.IsControlledBy(&r, d) })
	if len(versions) == 0 {
		return nil, nil
	}
	slices.SortFunc(versions, func(a, b appsv1.ReplicaSet) int { return revision(b) - revision(a) })

	now, since := versions[0], versions[0].CreationTimestamp
	if len(versions) == 1 {
		return []string{fmt.Sprintf("Deployment %s, unchanged since %s: %s", name, date(since), containers(now))}, nil
	}
	last := versions[1]
	changed := "changed at " + date(since)
	if since.Before(&last.CreationTimestamp) { // a rollback uses the old ReplicaSet again
		changed = "rolled back after " + date(last.CreationTimestamp)
	}
	was := containers(last)
	if was == containers(now) {
		was = "the same images, memory limits and readiness probes, so something else changed or it was only restarted"
	}
	return []string{fmt.Sprintf("Deployment %s, %s: %s. Before that: %s", name, changed, containers(now), was)}, nil
}

func revision(r appsv1.ReplicaSet) int {
	n, _ := strconv.Atoi(r.Annotations["deployment.kubernetes.io/revision"])
	return n
}

func date(t metav1.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

func containers(r appsv1.ReplicaSet) string {
	var all []string
	for _, c := range r.Spec.Template.Spec.Containers {
		all = append(all, container(c))
	}
	return strings.Join(all, "; ")
}

// container leaves out environment variables, as they can contain secrets.
func container(c corev1.Container) string {
	limit, probe := "none", "yes"
	if m, ok := c.Resources.Limits[corev1.ResourceMemory]; ok {
		limit = m.String()
	}
	if c.ReadinessProbe == nil {
		probe = "no"
	}
	return fmt.Sprintf("container %s (image %s, memory limit %s, readiness probe: %s)", c.Name, c.Image, limit, probe)
}
