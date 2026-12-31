package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// Accepted is Strato's answer to a change that a host carries out later.
type Accepted struct {
	Resource         json.RawMessage `json:"resource"`
	TargetGeneration int64           `json:"targetGeneration"`
	MutationID       string          `json:"mutationId"`
}

// resourceID reads the ID of the object that the change is about.
func (a *Accepted) resourceID() (string, error) {
	var r struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(a.Resource, &r); err != nil || r.ID == "" {
		return "", errors.New("the request was accepted, but the answer has no resource ID")
	}
	return r.ID, nil
}

// Operation is the record of one change.
type Operation struct {
	ID           string `json:"id"`
	ResourceKind string `json:"resourceKind"`
	ResourceID   string `json:"resourceId"`
	Kind         string `json:"kind"`
	Status       string `json:"status"`
	Error        string `json:"error"`
}

// OperationError says that Strato accepted a change, and that it then failed.
type OperationError struct{ Operation Operation }

func (e *OperationError) Error() string {
	reason := e.Operation.Error
	if reason == "" {
		reason = "Strato gave no reason"
	}
	return fmt.Sprintf("the %s failed: %s (operation %s)", e.Operation.Kind, reason, e.Operation.ID)
}

// Wait returns once the operation has succeeded. Only the operation's own
// record says that: an object's status can look right before a change starts.
func (c *Client) Wait(ctx context.Context, operationID string) error {
	if operationID == "" {
		return nil
	}
	delay := c.pollMin
	for {
		var op Operation
		if err := c.do(ctx, http.MethodGet, "/api/operations/"+operationID, nil, &op); err != nil {
			return waitError(ctx, operationID, err)
		}
		switch op.Status {
		case "succeeded":
			return nil
		case "failed":
			return &OperationError{Operation: op}
		}
		if err := sleep(ctx, delay); err != nil {
			return waitError(ctx, operationID, err)
		}
		delay = min(delay*3/2, c.pollMax)
	}
}

func waitError(ctx context.Context, operationID string, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("operation %s didn't finish in time. Strato goes on with it. "+
			"To wait longer, raise the resource's timeout", operationID)
	}
	return fmt.Errorf("waiting for operation %s: %w", operationID, err)
}
