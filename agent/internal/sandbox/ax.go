package sandbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/ax/pkg/apis/v1alpha1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"
)

// AX runs sandboxes as tasks of AX.
type AX struct {
	client    v1alpha1.AXClient
	templates map[string]*v1alpha1.Task // by kind
}

// ownerLabel marks the tasks that an AX made.
const ownerLabel, owner = "made-by", "triage-agent"

// NewAX returns the AX server at addr. dir has a task as KIND.yaml for each kind of sandbox.
func NewAX(addr, dir string) (*AX, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("there are no templates in %q", dir)
	}
	a := &AX{templates: map[string]*v1alpha1.Task{}}
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		task := &v1alpha1.Task{}
		if err := yaml.Unmarshal(text, task); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if task.GetMetadata().GetAtespace() == "" || len(task.GetSpec().GetCommands()) == 0 {
			return nil, fmt.Errorf("%s needs an atespace and commands", file)
		}
		a.templates[strings.TrimSuffix(filepath.Base(file), ".yaml")] = task
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials())) // AX has no TLS inside the cluster
	if err != nil {
		return nil, err
	}
	a.client = v1alpha1.NewAXClient(conn)
	return a, nil
}

// task returns the task to create.
func (a *AX) task(name, kind, arg string) (*v1alpha1.Task, error) {
	template := a.templates[kind]
	if template == nil {
		return nil, fmt.Errorf("there is no template for %q", kind)
	}
	task := proto.CloneOf(template)
	task.Metadata.Name = name
	if task.Metadata.Labels == nil {
		task.Metadata.Labels = map[string]string{}
	}
	task.Metadata.Labels[ownerLabel] = owner
	task.Spec.Commands = append(task.Spec.Commands, arg)
	return task, nil
}

// atespace returns that of all templates.
func (a *AX) atespace() string {
	for _, t := range a.templates {
		return t.Metadata.Atespace
	}
	return ""
}

// Create implements API.
func (a *AX) Create(ctx context.Context, name, kind, arg string) error {
	task, err := a.task(name, kind, arg)
	if err != nil {
		return err
	}
	_, err = a.client.CreateTask(ctx, &v1alpha1.CreateTaskRequest{Task: task})
	return err
}

// Resume implements API.
func (a *AX) Resume(ctx context.Context, name string) error {
	_, err := a.client.ResumeTask(ctx, &v1alpha1.ResumeTaskRequest{Atespace: a.atespace(), Name: name})
	return err
}

// Suspend implements API.
func (a *AX) Suspend(ctx context.Context, name string) error {
	_, err := a.client.SuspendTask(ctx, &v1alpha1.SuspendTaskRequest{Atespace: a.atespace(), Name: name})
	return err
}

// Delete implements API.
func (a *AX) Delete(ctx context.Context, name string) error {
	_, err := a.client.DeleteTask(ctx, &v1alpha1.DeleteTaskRequest{Atespace: a.atespace(), Name: name})
	return err
}

// List implements API.
func (a *AX) List(ctx context.Context) ([]Info, error) {
	var all []Info
	for page := ""; ; {
		found, err := a.client.ListTasks(ctx, &v1alpha1.ListTasksRequest{Atespace: a.atespace(), PageSize: 200, PageToken: page})
		if err != nil {
			return nil, err
		}
		for _, t := range found.GetTasks() {
			state := t.GetStatus().GetState()
			if t.GetMetadata().GetLabels()[ownerLabel] != owner || state == v1alpha1.TaskState_TASK_STATE_DELETING {
				continue
			}
			all = append(all, Info{Name: t.Metadata.Name, Created: t.Metadata.CreateTime.AsTime(),
				Awake: state != v1alpha1.TaskState_TASK_STATE_SUSPENDED && state != v1alpha1.TaskState_TASK_STATE_CRASHED})
		}
		if page = found.GetNextPageToken(); page == "" {
			return all, nil
		}
	}
}
