package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"
)

// get reads one object.
func get[T any](ctx context.Context, c *Client, path string) (*T, error) {
	var out T
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// send sends in and returns the object that Strato answers with.
func send[T any](ctx context.Context, c *Client, method, path string, in any) (*T, error) {
	var out T
	if err := c.do(ctx, method, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// remove deletes an object. One that is gone already counts as deleted.
func (c *Client) remove(ctx context.Context, path string) error {
	if err := c.do(ctx, http.MethodDelete, path, nil, nil); err != nil && !IsNotFound(err) {
		return err
	}
	return nil
}

// change sends a request that a host carries out, and returns Strato's answer
// without waiting.
func (c *Client) change(ctx context.Context, method, path string, in any) (*Accepted, error) {
	var accepted Accepted
	err := c.do(ctx, method, path, in, &accepted, withIdempotencyKey(uuid.NewString()))
	return &accepted, err
}

// changeAndWait is change, and returns when the host is done.
func (c *Client) changeAndWait(ctx context.Context, method, path string, in any) error {
	accepted, err := c.change(ctx, method, path, in)
	if err != nil {
		return err
	}
	return c.Wait(ctx, accepted.MutationID)
}

// create asks for an object and returns its ID and the operation to wait for.
func (c *Client) create(ctx context.Context, path string, in any) (id, operationID string, err error) {
	accepted, err := c.change(ctx, http.MethodPost, path, in)
	if err != nil {
		return "", "", err
	}
	id, err = accepted.resourceID()
	return id, accepted.MutationID, err
}

// removeAndWait deletes an object that lives on a host.
func (c *Client) removeAndWait(ctx context.Context, path string) error {
	accepted, err := c.change(ctx, http.MethodDelete, path, nil)
	if IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	err = c.Wait(ctx, accepted.MutationID)
	// The operation's record can go together with the object.
	if IsNotFound(err) && IsNotFound(c.do(ctx, http.MethodGet, path, nil, nil)) {
		return nil
	}
	return err
}

func projectQuery(projectID string) url.Values {
	if projectID == "" {
		return nil
	}
	return url.Values{"project_id": {projectID}}
}

// OpenAPI returns the description of the API that this control plane serves.
func (c *Client) OpenAPI(ctx context.Context) ([]byte, error) {
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return nil, err
	}
	data, _, err := c.send(ctx, http.MethodGet, "/api/openapi.yaml", nil, token, requestOptions{})
	return data, err
}

// Organizations, sites and projects

func (c *Client) ListOrganizations(ctx context.Context) ([]Organization, error) {
	var out []Organization
	return out, c.do(ctx, http.MethodGet, "/api/organizations", nil, &out)
}

func (c *Client) ListSites(ctx context.Context) ([]Site, error) {
	return listAll[Site](ctx, c, "/api/sites", nil)
}

func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var out []Project
	return out, c.do(ctx, http.MethodGet, "/api/projects", nil, &out)
}

func (c *Client) GetProject(ctx context.Context, id string) (*Project, error) {
	return get[Project](ctx, c, "/api/projects/"+id)
}

func (c *Client) CreateProject(ctx context.Context, organizationID, folderID string, in CreateProject) (*Project, error) {
	path := "/api/organizations/" + organizationID
	if folderID != "" {
		path += "/ous/" + folderID
	}
	return send[Project](ctx, c, http.MethodPost, path+"/projects", in)
}

func (c *Client) UpdateProject(ctx context.Context, id string, in UpdateProject) (*Project, error) {
	return send[Project](ctx, c, http.MethodPut, "/api/projects/"+id, in)
}

func (c *Client) DeleteProject(ctx context.Context, id string) error {
	return c.remove(ctx, "/api/projects/"+id)
}

// Images

func (c *Client) ListImages(ctx context.Context, projectID string) ([]Image, error) {
	return listAll[Image](ctx, c, "/api/projects/"+projectID+"/images", nil)
}

func (c *Client) GetImage(ctx context.Context, projectID, id string) (*Image, error) {
	return get[Image](ctx, c, "/api/projects/"+projectID+"/images/"+id)
}

func (c *Client) CreateImage(ctx context.Context, projectID string, in CreateImage) (*Image, error) {
	return send[Image](ctx, c, http.MethodPost, "/api/projects/"+projectID+"/images", in)
}

// WaitForImage returns the image once it can be used.
func (c *Client) WaitForImage(ctx context.Context, projectID, id string) (*Image, error) {
	delay := c.pollMin
	for {
		image, err := c.GetImage(ctx, projectID, id)
		if err != nil {
			return nil, err
		}
		switch image.Status {
		case "ready":
			return image, nil
		case "error":
			reason := image.ErrorMessage
			if reason == "" {
				reason = "Strato gave no reason"
			}
			return nil, errors.New("the import failed: " + reason)
		}
		if err := sleep(ctx, delay); err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, errors.New("the import didn't finish in time. Strato goes on with it. " +
					"To wait longer, raise the resource's timeout")
			}
			return nil, err
		}
		delay = min(delay*3/2, c.pollMax)
	}
}

func (c *Client) UpdateImage(ctx context.Context, projectID, id string, in UpdateImage) (*Image, error) {
	return send[Image](ctx, c, http.MethodPut, "/api/projects/"+projectID+"/images/"+id, in)
}

func (c *Client) DeleteImage(ctx context.Context, projectID, id string) error {
	return c.remove(ctx, "/api/projects/"+projectID+"/images/"+id)
}

// Networks

func (c *Client) ListNetworks(ctx context.Context, projectID string) ([]Network, error) {
	return listAll[Network](ctx, c, "/api/networks", projectQuery(projectID))
}

func (c *Client) GetNetwork(ctx context.Context, id string) (*Network, error) {
	return get[Network](ctx, c, "/api/networks/"+id)
}

func (c *Client) CreateNetwork(ctx context.Context, in CreateNetwork) (*Network, error) {
	return send[Network](ctx, c, http.MethodPost, "/api/networks", in)
}

func (c *Client) UpdateNetwork(ctx context.Context, id string, in NetworkSettings) (*Network, error) {
	return send[Network](ctx, c, http.MethodPut, "/api/networks/"+id, in)
}

func (c *Client) DeleteNetwork(ctx context.Context, id string) error {
	return c.remove(ctx, "/api/networks/"+id)
}

// Security groups

func (c *Client) ListSecurityGroups(ctx context.Context, projectID string) ([]SecurityGroup, error) {
	return listAll[SecurityGroup](ctx, c, "/api/security-groups", projectQuery(projectID))
}

func (c *Client) GetSecurityGroup(ctx context.Context, id string) (*SecurityGroup, error) {
	return get[SecurityGroup](ctx, c, "/api/security-groups/"+id)
}

func (c *Client) CreateSecurityGroup(ctx context.Context, in CreateSecurityGroup) (*SecurityGroup, error) {
	return send[SecurityGroup](ctx, c, http.MethodPost, "/api/security-groups", in)
}

func (c *Client) UpdateSecurityGroup(ctx context.Context, id string, in UpdateSecurityGroup) (*SecurityGroup, error) {
	return send[SecurityGroup](ctx, c, http.MethodPut, "/api/security-groups/"+id, in)
}

func (c *Client) DeleteSecurityGroup(ctx context.Context, id string) error {
	return c.remove(ctx, "/api/security-groups/"+id)
}

func (c *Client) CreateSecurityGroupRule(ctx context.Context, groupID string, in CreateSecurityGroupRule) (*SecurityGroupRule, error) {
	return send[SecurityGroupRule](ctx, c, http.MethodPost, "/api/security-groups/"+groupID+"/rules", in)
}

func (c *Client) DeleteSecurityGroupRule(ctx context.Context, groupID, id string) error {
	return c.remove(ctx, "/api/security-groups/"+groupID+"/rules/"+id)
}

func (c *Client) AttachSecurityGroup(ctx context.Context, groupID string, in SecurityGroupAttachment) error {
	return c.do(ctx, http.MethodPost, "/api/security-groups/"+groupID+"/attach", in, nil)
}

func (c *Client) DetachSecurityGroup(ctx context.Context, groupID string, in SecurityGroupAttachment) error {
	return c.do(ctx, http.MethodPost, "/api/security-groups/"+groupID+"/detach", in, nil)
}

// VMs

func (c *Client) GetVM(ctx context.Context, id string) (*VM, error) {
	return get[VM](ctx, c, "/api/vms/"+id)
}

// CreateVM returns the new VM's ID and the operation that places it on a host.
func (c *Client) CreateVM(ctx context.Context, in CreateVM) (id, operationID string, err error) {
	return c.create(ctx, "/api/vms", in)
}

// UpdateVM changes a VM and waits if a host has to do something for it.
func (c *Client) UpdateVM(ctx context.Context, id string, in UpdateVM) error {
	// Strato answers with the VM if nothing is left to do, and with an operation
	// otherwise.
	return c.changeAndWait(ctx, http.MethodPut, "/api/vms/"+id, in)
}

// VMAction runs start, stop or resume and waits for it.
func (c *Client) VMAction(ctx context.Context, id, action string) error {
	return c.changeAndWait(ctx, http.MethodPost, "/api/vms/"+id+"/"+action, nil)
}

func (c *Client) DeleteVM(ctx context.Context, id string) error {
	return c.removeAndWait(ctx, "/api/vms/"+id)
}

// Volumes

func (c *Client) GetVolume(ctx context.Context, id string) (*Volume, error) {
	return get[Volume](ctx, c, "/api/volumes/"+id)
}

// CreateVolume returns the new volume's ID and the operation that makes it.
func (c *Client) CreateVolume(ctx context.Context, in CreateVolume) (id, operationID string, err error) {
	return c.create(ctx, "/api/volumes", in)
}

func (c *Client) UpdateVolume(ctx context.Context, id string, in UpdateVolume) error {
	return c.do(ctx, http.MethodPut, "/api/volumes/"+id, in, nil)
}

func (c *Client) ResizeVolume(ctx context.Context, id string, in ResizeVolume) error {
	return c.changeAndWait(ctx, http.MethodPost, "/api/volumes/"+id+"/resize", in)
}

func (c *Client) SetVolumeIOLimits(ctx context.Context, id string, in VolumeIOLimits) error {
	return c.changeAndWait(ctx, http.MethodPost, "/api/volumes/"+id+"/io-limits", in)
}

func (c *Client) DeleteVolume(ctx context.Context, id string) error {
	return c.removeAndWait(ctx, "/api/volumes/"+id)
}

// AttachVolume returns the operation that plugs the volume in.
func (c *Client) AttachVolume(ctx context.Context, id string, in AttachVolume) (operationID string, err error) {
	accepted, err := c.change(ctx, http.MethodPost, "/api/volumes/"+id+"/attach", in)
	return accepted.MutationID, err
}

func (c *Client) DetachVolume(ctx context.Context, id string) error {
	return c.changeAndWait(ctx, http.MethodPost, "/api/volumes/"+id+"/detach", nil)
}

// Load balancers

func (c *Client) GetLoadBalancer(ctx context.Context, id string) (*LoadBalancer, error) {
	return get[LoadBalancer](ctx, c, "/api/load-balancers/"+id)
}

func (c *Client) CreateLoadBalancer(ctx context.Context, in CreateLoadBalancer) (*LoadBalancer, error) {
	return send[LoadBalancer](ctx, c, http.MethodPost, "/api/load-balancers", in)
}

func (c *Client) UpdateLoadBalancer(ctx context.Context, id string, in UpdateLoadBalancer) (*LoadBalancer, error) {
	return send[LoadBalancer](ctx, c, http.MethodPut, "/api/load-balancers/"+id, in)
}

func (c *Client) DeleteLoadBalancer(ctx context.Context, id string) error {
	return c.remove(ctx, "/api/load-balancers/"+id)
}

func (c *Client) CreateListener(ctx context.Context, loadBalancerID string, in ListenerPorts) (*Listener, error) {
	return send[Listener](ctx, c, http.MethodPost, "/api/load-balancers/"+loadBalancerID+"/listeners", in)
}

func (c *Client) UpdateListener(ctx context.Context, loadBalancerID, id string, in ListenerPorts) (*Listener, error) {
	return send[Listener](ctx, c, http.MethodPut, "/api/load-balancers/"+loadBalancerID+"/listeners/"+id, in)
}

func (c *Client) DeleteListener(ctx context.Context, loadBalancerID, id string) error {
	return c.remove(ctx, "/api/load-balancers/"+loadBalancerID+"/listeners/"+id)
}

func (c *Client) CreateBackend(ctx context.Context, loadBalancerID string, in CreateBackend) (*Backend, error) {
	return send[Backend](ctx, c, http.MethodPost, "/api/load-balancers/"+loadBalancerID+"/backends", in)
}

func (c *Client) DeleteBackend(ctx context.Context, loadBalancerID, id string) error {
	return c.remove(ctx, "/api/load-balancers/"+loadBalancerID+"/backends/"+id)
}

// Floating IPs

func (c *Client) ListFloatingIPPools(ctx context.Context) ([]FloatingIPPool, error) {
	return listAll[FloatingIPPool](ctx, c, "/api/floating-ip-pools", nil)
}

func (c *Client) GetFloatingIP(ctx context.Context, id string) (*FloatingIP, error) {
	return get[FloatingIP](ctx, c, "/api/floating-ips/"+id)
}

func (c *Client) CreateFloatingIP(ctx context.Context, in CreateFloatingIP) (*FloatingIP, error) {
	var out FloatingIP
	err := c.do(ctx, http.MethodPost, "/api/floating-ips", in, &out, withIdempotencyKey(uuid.NewString()))
	return &out, err
}

func (c *Client) UpdateFloatingIP(ctx context.Context, id string, in UpdateFloatingIP) (*FloatingIP, error) {
	return send[FloatingIP](ctx, c, http.MethodPut, "/api/floating-ips/"+id, in)
}

func (c *Client) DeleteFloatingIP(ctx context.Context, id string) error {
	return c.remove(ctx, "/api/floating-ips/"+id)
}

func (c *Client) AttachFloatingIP(ctx context.Context, id string, in AttachFloatingIP) (*FloatingIP, error) {
	return send[FloatingIP](ctx, c, http.MethodPost, "/api/floating-ips/"+id+"/attach", in)
}

func (c *Client) DetachFloatingIP(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/api/floating-ips/"+id+"/detach", nil, nil)
}
