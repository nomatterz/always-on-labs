package jobs

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/ax/pkg/apis/v1alpha1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// AXTask is a reasoner that runs as a task of AX.
type AXTask struct {
	client         v1alpha1.AXClient
	atespace, name string
}

// NewAXTask returns the task with the given name, as atespace/name, of the AX server at addr.
func NewAXTask(addr, task string) (*AXTask, error) {
	atespace, name, ok := strings.Cut(task, "/")
	if !ok || atespace == "" || name == "" {
		return nil, fmt.Errorf("%q is not of the form atespace/name", task)
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials())) // AX has no TLS inside the cluster
	if err != nil {
		return nil, err
	}
	return &AXTask{client: v1alpha1.NewAXClient(conn), atespace: atespace, name: name}, nil
}

// Resume starts the task and returns once its command runs.
func (t *AXTask) Resume(ctx context.Context) error {
	_, err := t.client.ResumeTask(ctx, &v1alpha1.ResumeTaskRequest{Atespace: t.atespace, Name: t.name})
	return err
}

// Suspend stops the task, which then uses no worker.
func (t *AXTask) Suspend(ctx context.Context) error {
	_, err := t.client.SuspendTask(ctx, &v1alpha1.SuspendTaskRequest{Atespace: t.atespace, Name: t.name})
	return err
}
