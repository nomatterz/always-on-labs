package lookup

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

var spec = corev1.PodSpec{Containers: []corev1.Container{{Name: "email", Image: "email:1",
	Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("100Mi")}}}}}

func TestKilledContainerIsExplained(t *testing.T) {
	expectStopped(t, "OOMKilled, exit code 137", corev1.ContainerStatus{Name: "email",
		State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
		LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137}}})
}

func TestContainerThatCannotStartIsExplained(t *testing.T) {
	expectStopped(t, "ImagePullBackOff", corev1.ContainerStatus{Name: "email",
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}})
}

func TestHealthyPodSaysNothing(t *testing.T) {
	expectStopped(t, "", corev1.ContainerStatus{Name: "email", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}})
}

func TestMissingObjectIsReported(t *testing.T) {
	expectObject(t, "", "v1", "Pod", "shop", "email", "Pod email no longer exists")
}

func TestProblemOfNodeIsExplained(t *testing.T) {
	expectObject(t, `{"status":{"conditions":[{"type":"MemoryPressure","status":"True","reason":"LowMemory","message":"too full"},{"type":"Ready","status":"True"}]}}`,
		"v1", "Node", "", "n1", "Node n1 has MemoryPressure=True: LowMemory too full")
}

func TestHealthyNodeSaysNothing(t *testing.T) {
	expectObject(t, `{"status":{"conditions":[{"type":"MemoryPressure","status":"False"},{"type":"Ready","status":"True"}]}}`, "v1", "Node", "", "n1")
}

func TestObjectOfOtherAPIGroupIsFound(t *testing.T) {
	expectObject(t, `{"status":{"conditions":[{"type":"Failed","status":"True","reason":"BackoffLimitExceeded"}]}}`,
		"batch/v1", "Job", "shop", "backup", "Job backup has Failed=True: BackoffLimitExceeded")
}

func TestPendingVolumeClaimIsExplained(t *testing.T) {
	expectObject(t, `{"status":{"phase":"Pending"}}`, "v1", "PersistentVolumeClaim", "shop", "data", "PersistentVolumeClaim data is Pending")
}

// expectObject looks up an object that the API server has as json, or lacks if that is empty.
func expectObject(t *testing.T, json, apiVersion, kind, namespace, name string, want ...string) {
	t.Helper()
	paths := map[string]string{"Pod": "/api/v1/namespaces/shop/pods/email", "Node": "/api/v1/nodes/n1",
		"Job": "/apis/batch/v1/namespaces/shop/jobs/backup", "PersistentVolumeClaim": "/api/v1/namespaces/shop/persistentvolumeclaims/data",
		"PodDisruptionBudget": "/apis/policy/v1/namespaces/shop/poddisruptionbudgets/cart"}
	got, err := Object(t.Context(), serve(t, paths[kind], json), apiVersion, kind, namespace, name)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q and %v, want %q", got, err, want)
	}
}

func TestChangeOfDeploymentIsShown(t *testing.T) {
	expectDeployment(t, "changed at 2026-12-21 02:00 UTC: container email (image email:2, memory limit none, readiness probe: no). Before that: container email (image email:1,",
		version(1, 1, "email:1"), version(2, 2, "email:2"))
}

func TestRestartIsNoChangeOfImage(t *testing.T) {
	expectDeployment(t, "Before that: the same images", version(1, 1, "email:1"), version(2, 2, "email:1"))
}

func TestRollbackIsNotDatedByOldVersion(t *testing.T) {
	expectDeployment(t, "rolled back after 2026-12-21 02:00 UTC: container email (image email:1,", version(3, 1, "email:1"), version(2, 2, "email:2"))
}

func TestEnvironmentIsNotShown(t *testing.T) {
	v := version(1, 1, "email:1")
	v.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "PASSWORD", Value: "hunter2"}}
	if got := deployment(t, v); strings.Contains(got, "hunter2") {
		t.Errorf("got %q, want no environment", got)
	}
}

// version returns a ReplicaSet of the Deployment, created at an hour of 21 December.
func version(revision, hour int, image string) *appsv1.ReplicaSet {
	yes := true
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: image + strconv.Itoa(revision), Labels: map[string]string{"app": "email"},
			CreationTimestamp: metav1.Date(2026, 12, 21, hour, 0, 0, 0, time.UTC),
			Annotations:       map[string]string{"deployment.kubernetes.io/revision": strconv.Itoa(revision)},
			OwnerReferences:   []metav1.OwnerReference{{UID: "1", Controller: &yes}}},
		Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "email", Image: image}}}}},
	}
}

func deployment(t *testing.T, versions ...runtime.Object) string {
	t.Helper()
	d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "email", UID: "1"},
		Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "email"}}}}
	got, err := Deployment(t.Context(), fake.NewClientset(append(versions, d)...), "shop", "email")
	if err != nil || len(got) != 1 {
		t.Fatalf("got %q and %v, want one line", got, err)
	}
	return got[0]
}

func expectDeployment(t *testing.T, want string, versions ...runtime.Object) {
	t.Helper()
	if got := deployment(t, versions...); !strings.Contains(got, want) {
		t.Errorf("got %q, want %q in it", got, want)
	}
}

func expectStopped(t *testing.T, want string, status corev1.ContainerStatus) {
	t.Helper()
	got := stopped(corev1.Pod{Spec: spec, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{status}}})
	if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || !strings.HasSuffix(got[0], want)) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHealthyDisruptionBudgetSaysNothing(t *testing.T) {
	expectObject(t, `{"status":{"conditions":[{"type":"DisruptionAllowed","status":"True","reason":"SufficientPods"}]}}`, "policy/v1", "PodDisruptionBudget", "shop", "cart")
}

// serve returns a client of an API server that has only the object at path as json, or lacks it if that is empty.
func serve(t *testing.T, path, json string) kubernetes.Interface {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if json == "" {
			w.WriteHeader(http.StatusNotFound)
			json = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`
		}
		io.WriteString(w, json)
	}))
	t.Cleanup(server.Close)
	return kubernetes.NewForConfigOrDie(&rest.Config{Host: server.URL})
}

func TestMissingObjectIsGone(t *testing.T) { expectState(t, Gone, "") }

func TestReadyObjectIsHealthy(t *testing.T) {
	expectState(t, Healthy, `{"status":{"conditions":[{"type":"Ready","status":"True"}]}}`)
}

func TestObjectThatIsNotReadyIsBroken(t *testing.T) {
	expectState(t, Broken, `{"status":{"phase":"Running","conditions":[{"type":"Ready","status":"False"}]}}`)
}

func TestReadyPodThatCrashedBeforeIsHealthy(t *testing.T) {
	expectState(t, Healthy, `{"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}],
		"containerStatuses":[{"name":"email","lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}}]}}`)
}

func TestCompletedPodIsHealthy(t *testing.T) {
	expectState(t, Healthy, `{"status":{"phase":"Succeeded","conditions":[{"type":"Ready","status":"False","reason":"PodCompleted"}]}}`)
}

func TestStateOfFailedObjectStaysUnknown(t *testing.T) {
	expectState(t, Unknown, `{"status":{"conditions":[{"type":"Failed","status":"True"}]}}`)
}

func TestReplicaSetWithAllPodsReadyIsHealthy(t *testing.T) {
	expectState(t, Healthy, `{"spec":{"replicas":2},"status":{"replicas":2,"readyReplicas":2}}`)
}

func TestReplicaSetThatLacksPodsIsBroken(t *testing.T) {
	expectState(t, Broken, `{"spec":{"replicas":2},"status":{"replicas":1,"readyReplicas":1}}`)
}

func TestDaemonSetWithAllPodsReadyIsHealthy(t *testing.T) {
	expectState(t, Healthy, `{"status":{"desiredNumberScheduled":3,"numberReady":3}}`)
}

func TestStateOfObjectWithoutConditionsIsUnknown(t *testing.T) {
	expectState(t, Unknown, `{"status":{}}`)
}

func TestAutoscalerAtItsMinimumIsHealthy(t *testing.T) {
	expectState(t, Healthy, `{"status":{"conditions":[{"type":"ScalingLimited","status":"True"},{"type":"ScalingActive","status":"True"}]}}`)
}

func TestUnknownKindIsNotGone(t *testing.T) {
	if got, err := StateOf(t.Context(), serve(t, "/none", ""), "example.com/v1", "Widget", "shop", "email"); got == Gone || err == nil {
		t.Errorf("got %q and %v, want an error", got, err)
	}
}

func expectState(t *testing.T, want State, json string) {
	t.Helper()
	got, err := StateOf(t.Context(), serve(t, "/api/v1/namespaces/shop/pods/email", json), "v1", "Pod", "shop", "email")
	if err != nil || got != want {
		t.Errorf("got %q and %v, want %q", got, err, want)
	}
}
