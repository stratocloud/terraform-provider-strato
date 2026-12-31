package client

// The types here hold the fields that the provider uses. TestAccOpenAPI checks
// their names against the description that a real control plane serves.
//
// In a request, a nil pointer or map leaves the field out, and Strato then keeps
// the current value. An empty map clears it.

type Labels = map[string]string

type Organization struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type Site struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	OrganizationID string `json:"organizationId"`
}

type Project struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Description          string   `json:"description"`
	OrganizationID       string   `json:"organizationId"`
	OrganizationalUnitID string   `json:"organizationalUnitId"`
	Path                 string   `json:"path"`
	DefaultEnvironment   string   `json:"defaultEnvironment"`
	Environments         []string `json:"environments"`
	Labels               Labels   `json:"labels"`
	Annotations          Labels   `json:"annotations"`
}

type CreateProject struct {
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	DefaultEnvironment string   `json:"defaultEnvironment,omitempty"`
	Environments       []string `json:"environments,omitempty"`
	Labels             Labels   `json:"labels,omitempty"`
	Annotations        Labels   `json:"annotations,omitempty"`
}

type UpdateProject struct {
	Name                 *string  `json:"name,omitempty"`
	Description          *string  `json:"description,omitempty"`
	DefaultEnvironment   string   `json:"defaultEnvironment,omitempty"`
	Environments         []string `json:"environments,omitempty"`
	OrganizationID       string   `json:"organizationId,omitempty"`
	OrganizationalUnitID string   `json:"organizationalUnitId,omitempty"`
	Labels               *Labels  `json:"labels,omitempty"`
	Annotations          *Labels  `json:"annotations,omitempty"`
}

type Image struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	ProjectID      string `json:"projectId"`
	Architecture   string `json:"architecture"`
	Checksum       string `json:"checksum"`
	Format         string `json:"format"`
	Size           int64  `json:"size"`
	Status         string `json:"status"`
	SourceURL      string `json:"sourceURL"`
	ErrorMessage   string `json:"errorMessage"`
	DefaultCPU     *int64 `json:"defaultCpu"`
	DefaultMemory  *int64 `json:"defaultMemory"`
	DefaultDisk    *int64 `json:"defaultDisk"`
	DefaultCmdline string `json:"defaultCmdline"`
	Labels         Labels `json:"labels"`
	Annotations    Labels `json:"annotations"`
}

type CreateImage struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	SourceURL      string `json:"sourceURL"`
	Architecture   string `json:"architecture,omitempty"`
	Checksum       string `json:"checksum,omitempty"`
	DefaultCPU     *int64 `json:"defaultCpu,omitempty"`
	DefaultMemory  *int64 `json:"defaultMemory,omitempty"`
	DefaultDisk    *int64 `json:"defaultDisk,omitempty"`
	DefaultCmdline string `json:"defaultCmdline,omitempty"`
	Labels         Labels `json:"labels,omitempty"`
	Annotations    Labels `json:"annotations,omitempty"`
}

type UpdateImage struct {
	Name           *string `json:"name,omitempty"`
	Description    *string `json:"description,omitempty"`
	DefaultCPU     *int64  `json:"defaultCpu,omitempty"`
	DefaultMemory  *int64  `json:"defaultMemory,omitempty"`
	DefaultDisk    *int64  `json:"defaultDisk,omitempty"`
	DefaultCmdline *string `json:"defaultCmdline,omitempty"`
	Labels         *Labels `json:"labels,omitempty"`
	Annotations    *Labels `json:"annotations,omitempty"`
}

type Network struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	ProjectID            string   `json:"projectId"`
	SiteID               string   `json:"siteId"`
	Subnet               string   `json:"subnet"`
	Gateway              string   `json:"gateway"`
	Subnet6              string   `json:"subnet6"`
	Gateway6             string   `json:"gateway6"`
	DHCPEnabled          bool     `json:"dhcpEnabled"`
	DNSServers           []string `json:"dnsServers"`
	DomainName           string   `json:"domainName"`
	LeaseTime            *int64   `json:"leaseTime"`
	ExternalAccess       bool     `json:"externalAccess"`
	MetadataEnabled      bool     `json:"metadataEnabled"`
	ResolverEnabled      bool     `json:"resolverEnabled"`
	PrivateObjectStorage bool     `json:"privateObjectStorage"`
	Labels               Labels   `json:"labels"`
	Annotations          Labels   `json:"annotations"`
}

// NetworkSettings are the fields that both creating and updating a network take.
type NetworkSettings struct {
	Name                 string    `json:"name,omitempty"`
	Subnet               string    `json:"subnet,omitempty"`
	Gateway              string    `json:"gateway,omitempty"`
	Subnet6              string    `json:"subnet6,omitempty"`
	Gateway6             string    `json:"gateway6,omitempty"`
	IPv6Enabled          *bool     `json:"ipv6Enabled,omitempty"`
	DHCPEnabled          *bool     `json:"dhcpEnabled,omitempty"`
	DNSServers           *[]string `json:"dnsServers,omitempty"`
	DomainName           *string   `json:"domainName,omitempty"`
	LeaseTime            *int64    `json:"leaseTime,omitempty"`
	ExternalAccess       *bool     `json:"externalAccess,omitempty"`
	MetadataEnabled      *bool     `json:"metadataEnabled,omitempty"`
	ResolverEnabled      *bool     `json:"resolverEnabled,omitempty"`
	PrivateObjectStorage *bool     `json:"privateObjectStorage,omitempty"`
	Labels               *Labels   `json:"labels,omitempty"`
	Annotations          *Labels   `json:"annotations,omitempty"`
}

type CreateNetwork struct {
	NetworkSettings
	ProjectID string `json:"projectId"`
	SiteID    string `json:"siteId"`
}

type SecurityGroup struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	ProjectID   string              `json:"projectId"`
	IsDefault   bool                `json:"isDefault"`
	Rules       []SecurityGroupRule `json:"rules"`
	Labels      Labels              `json:"labels"`
	Annotations Labels              `json:"annotations"`
}

type CreateSecurityGroup struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ProjectID   string `json:"projectId"`
	Labels      Labels `json:"labels,omitempty"`
	Annotations Labels `json:"annotations,omitempty"`
}

type UpdateSecurityGroup struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Labels      *Labels `json:"labels,omitempty"`
	Annotations *Labels `json:"annotations,omitempty"`
}

// SecurityGroupRule is a rule as Strato returns it.
type SecurityGroupRule struct {
	ID string `json:"id"`
	CreateSecurityGroupRule
}

type CreateSecurityGroupRule struct {
	Direction     string `json:"direction"`
	Ethertype     string `json:"ethertype"`
	ProtocolName  string `json:"protocolName,omitempty"`
	PortRangeMin  *int64 `json:"portRangeMin,omitempty"`
	PortRangeMax  *int64 `json:"portRangeMax,omitempty"`
	RemoteCIDR    string `json:"remoteCIDR,omitempty"`
	RemoteGroupID string `json:"remoteGroupId,omitempty"`
	Log           *bool  `json:"log,omitempty"`
	Description   string `json:"description,omitempty"`
}

type SecurityGroupAttachment struct {
	VMID        string `json:"vmId"`
	InterfaceID string `json:"interfaceId"`
}

type VM struct {
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	Hostname             string             `json:"hostname"`
	Description          string             `json:"description"`
	ImageID              string             `json:"imageId"`
	ProjectID            string             `json:"projectId"`
	Environment          string             `json:"environment"`
	Status               string             `json:"status"`
	HypervisorType       string             `json:"hypervisorType"`
	CPU                  int64              `json:"cpu"`
	MaxCPU               int64              `json:"maxCpu"`
	Memory               int64              `json:"memory"`
	MaxMemory            int64              `json:"maxMemory"`
	Disk                 int64              `json:"disk"`
	SecureBoot           bool               `json:"secureBoot"`
	TPMEnabled           bool               `json:"tpmEnabled"`
	GuestAgentEnabled    bool               `json:"guestAgentEnabled"`
	GuestIdentityEnabled bool               `json:"guestIdentityEnabled"`
	CPUType              string             `json:"cpuType"`
	GraphicsConsole      bool               `json:"graphicsConsole"`
	MetadataEnabled      bool               `json:"metadataEnabled"`
	MetadataSource       string             `json:"metadataSource"`
	SpiffeID             string             `json:"spiffeId"`
	NetworkInterfaces    []NetworkInterface `json:"networkInterfaces"`
	Labels               Labels             `json:"labels"`
	Annotations          Labels             `json:"annotations"`
}

type NetworkInterface struct {
	ID               string             `json:"id"`
	NetworkID        string             `json:"networkId"`
	MACAddress       string             `json:"macAddress"`
	Addresses        []InterfaceAddress `json:"addresses"`
	MTU              *int64             `json:"mtu"`
	OrderIndex       int                `json:"orderIndex"`
	SecurityGroupIDs []string           `json:"securityGroupIds"`
}

type InterfaceAddress struct {
	Family  string `json:"family"`
	Address string `json:"address"`
}

type CreateVM struct {
	Name                 string                     `json:"name"`
	Hostname             string                     `json:"hostname,omitempty"`
	Description          string                     `json:"description"`
	ImageID              string                     `json:"imageId"`
	ProjectID            string                     `json:"projectId"`
	PoolID               string                     `json:"poolId,omitempty"`
	BlockMode            string                     `json:"blockMode,omitempty"`
	Environment          string                     `json:"environment,omitempty"`
	CPU                  *int64                     `json:"cpu,omitempty"`
	Memory               *int64                     `json:"memory,omitempty"`
	Disk                 *int64                     `json:"disk,omitempty"`
	MaxCPU               *int64                     `json:"maxCpu,omitempty"`
	MaxMemory            *int64                     `json:"maxMemory,omitempty"`
	Cmdline              string                     `json:"cmdline,omitempty"`
	NetworkInterfaces    []CreateVMNetworkInterface `json:"networkInterfaces"`
	SSHPublicKey         string                     `json:"sshPublicKey,omitempty"`
	UserData             string                     `json:"userData,omitempty"`
	HypervisorType       string                     `json:"hypervisorType,omitempty"`
	SecureBoot           *bool                      `json:"secureBoot,omitempty"`
	TPM                  *bool                      `json:"tpm,omitempty"`
	GuestAgentEnabled    *bool                      `json:"guestAgentEnabled,omitempty"`
	GuestIdentityEnabled *bool                      `json:"guestIdentityEnabled,omitempty"`
	CPUType              string                     `json:"cpuType,omitempty"`
	GraphicsConsole      *bool                      `json:"graphicsConsole,omitempty"`
	MetadataEnabled      *bool                      `json:"metadataEnabled,omitempty"`
	MetadataSource       string                     `json:"metadataSource,omitempty"`
	Labels               Labels                     `json:"labels,omitempty"`
	Annotations          Labels                     `json:"annotations,omitempty"`
}

type CreateVMNetworkInterface struct {
	NetworkID        string   `json:"networkId"`
	SecurityGroupIDs []string `json:"securityGroupIds,omitempty"`
	MTU              *int64   `json:"mtu,omitempty"`
}

type UpdateVM struct {
	Name            *string `json:"name,omitempty"`
	Hostname        *string `json:"hostname,omitempty"`
	Description     *string `json:"description,omitempty"`
	CPU             *int64  `json:"cpu,omitempty"`
	Memory          *int64  `json:"memory,omitempty"`
	CPUType         *string `json:"cpuType,omitempty"`
	MetadataEnabled *bool   `json:"metadataEnabled,omitempty"`
	Labels          *Labels `json:"labels,omitempty"`
	Annotations     *Labels `json:"annotations,omitempty"`
}

type Volume struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Description      string          `json:"description"`
	ProjectID        string          `json:"projectId"`
	Environment      string          `json:"environment"`
	Size             int64           `json:"size"`
	Format           string          `json:"format"`
	Status           string          `json:"status"`
	PoolID           string          `json:"poolId"`
	VMID             string          `json:"vmId"`
	DeviceName       string          `json:"deviceName"`
	BootOrder        *int64          `json:"bootOrder"`
	ReadOnly         bool            `json:"readonly"`
	BlockMode        string          `json:"blockMode"`
	IOLimits         *VolumeIOLimits `json:"ioLimits"`
	SourceImageID    string          `json:"sourceImageId"`
	SourceSnapshotID string          `json:"sourceSnapshotId"`
	Labels           Labels          `json:"labels"`
	Annotations      Labels          `json:"annotations"`
}

// VolumeIOLimits replaces both limits: one that is nil is removed.
type VolumeIOLimits struct {
	IOPSTotal *int64 `json:"iopsTotal,omitempty"`
	BPSTotal  *int64 `json:"bpsTotal,omitempty"`
}

type CreateVolume struct {
	Name             string `json:"name"`
	Description      string `json:"description"`
	ProjectID        string `json:"projectId"`
	PoolID           string `json:"poolId,omitempty"`
	Environment      string `json:"environment,omitempty"`
	SizeGB           int64  `json:"sizeGB"`
	Format           string `json:"format,omitempty"`
	SourceImageID    string `json:"sourceImageId,omitempty"`
	SourceSnapshotID string `json:"sourceSnapshotId,omitempty"`
	BlockMode        string `json:"blockMode,omitempty"`
	VolumeIOLimits
	Labels      Labels `json:"labels,omitempty"`
	Annotations Labels `json:"annotations,omitempty"`
}

type UpdateVolume struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Labels      *Labels `json:"labels,omitempty"`
	Annotations *Labels `json:"annotations,omitempty"`
}

type ResizeVolume struct {
	SizeGB int64 `json:"sizeGB"`
}

type AttachVolume struct {
	VMID       string `json:"vmId"`
	DeviceName string `json:"deviceName,omitempty"`
	BootOrder  *int64 `json:"bootOrder,omitempty"`
	ReadOnly   *bool  `json:"readonly,omitempty"`
}

type LoadBalancer struct {
	ID               string      `json:"id"`
	Name             string      `json:"name"`
	ProjectID        string      `json:"projectId"`
	LogicalNetworkID string      `json:"logicalNetworkId"`
	VIP              string      `json:"vip"`
	Protocol         string      `json:"protocol"`
	HealthCheck      HealthCheck `json:"healthCheck"`
	Listeners        []Listener  `json:"listeners"`
	Backends         []Backend   `json:"backends"`
	Labels           Labels      `json:"labels"`
	Annotations      Labels      `json:"annotations"`
}

type HealthCheck struct {
	Enabled          bool  `json:"enabled"`
	IntervalSeconds  int64 `json:"intervalSeconds"`
	TimeoutSeconds   int64 `json:"timeoutSeconds"`
	SuccessThreshold int64 `json:"successThreshold"`
	FailureThreshold int64 `json:"failureThreshold"`
}

type CreateLoadBalancer struct {
	Name             string       `json:"name"`
	ProjectID        string       `json:"projectId,omitempty"`
	LogicalNetworkID string       `json:"logicalNetworkId"`
	Protocol         string       `json:"protocol"`
	HealthCheck      *HealthCheck `json:"healthCheck,omitempty"`
	Labels           Labels       `json:"labels,omitempty"`
	Annotations      Labels       `json:"annotations,omitempty"`
}

type UpdateLoadBalancer struct {
	Name        *string      `json:"name,omitempty"`
	Protocol    *string      `json:"protocol,omitempty"`
	HealthCheck *HealthCheck `json:"healthCheck,omitempty"`
	Labels      *Labels      `json:"labels,omitempty"`
	Annotations *Labels      `json:"annotations,omitempty"`
}

type Listener struct {
	ID string `json:"id"`
	ListenerPorts
}

type ListenerPorts struct {
	Port        int64 `json:"port"`
	BackendPort int64 `json:"backendPort"`
}

type Backend struct {
	ID        string `json:"id"`
	VMID      string `json:"vmId"`
	NICIndex  *int64 `json:"nicIndex"`
	IPAddress string `json:"ipAddress"`
}

type CreateBackend struct {
	VMID      string `json:"vmId,omitempty"`
	NICIndex  *int64 `json:"nicIndex,omitempty"`
	IPAddress string `json:"ipAddress,omitempty"`
}

type FloatingIPPool struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	CIDR           string `json:"cidr"`
	SiteID         string `json:"siteId"`
	OrganizationID string `json:"organizationId"`
}

type FloatingIP struct {
	ID             string `json:"id"`
	Address        string `json:"address"`
	PoolID         string `json:"poolId"`
	ProjectID      string `json:"projectId"`
	InterfaceID    string `json:"interfaceId"`
	VMID           string `json:"vmId"`
	LoadBalancerID string `json:"loadBalancerId"`
	Labels         Labels `json:"labels"`
	Annotations    Labels `json:"annotations"`
}

type CreateFloatingIP struct {
	PoolID      string `json:"poolId"`
	ProjectID   string `json:"projectId"`
	Labels      Labels `json:"labels,omitempty"`
	Annotations Labels `json:"annotations,omitempty"`
}

type UpdateFloatingIP struct {
	Labels      *Labels `json:"labels,omitempty"`
	Annotations *Labels `json:"annotations,omitempty"`
}

type AttachFloatingIP struct {
	VMID           string `json:"vmId,omitempty"`
	InterfaceID    string `json:"interfaceId,omitempty"`
	LoadBalancerID string `json:"loadBalancerId,omitempty"`
}

// Schemas names the type of each schema in Strato's OpenAPI description.
var Schemas = map[string]any{
	"OrganizationDetail":               Organization{},
	"SiteDetail":                       Site{},
	"ProjectDetail":                    Project{},
	"CreateProjectRequest":             CreateProject{},
	"UpdateProjectRequest":             UpdateProject{},
	"Image":                            Image{},
	"CreateImageRequest":               CreateImage{},
	"UpdateImageRequest":               UpdateImage{},
	"Network":                          Network{},
	"CreateNetworkRequest":             CreateNetwork{},
	"UpdateNetworkRequest":             NetworkSettings{},
	"SecurityGroup":                    SecurityGroup{},
	"CreateSecurityGroupRequest":       CreateSecurityGroup{},
	"UpdateSecurityGroupRequest":       UpdateSecurityGroup{},
	"SecurityGroupRule":                SecurityGroupRule{},
	"CreateSecurityGroupRuleRequest":   CreateSecurityGroupRule{},
	"AttachSecurityGroupRequest":       SecurityGroupAttachment{},
	"VMDetail":                         VM{},
	"NetworkInterface":                 NetworkInterface{},
	"InterfaceAddress":                 InterfaceAddress{},
	"CreateVMRequest":                  CreateVM{},
	"CreateVMNetworkInterfaceRequest":  CreateVMNetworkInterface{},
	"UpdateVMRequest":                  UpdateVM{},
	"Volume":                           Volume{},
	"VolumeIOLimits":                   VolumeIOLimits{},
	"SetVolumeIOLimitsRequest":         VolumeIOLimits{},
	"CreateVolumeRequest":              CreateVolume{},
	"UpdateVolumeRequest":              UpdateVolume{},
	"ResizeVolumeRequest":              ResizeVolume{},
	"AttachVolumeRequest":              AttachVolume{},
	"LoadBalancer":                     LoadBalancer{},
	"LoadBalancerHealthCheck":          HealthCheck{},
	"CreateLoadBalancerRequest":        CreateLoadBalancer{},
	"UpdateLoadBalancerRequest":        UpdateLoadBalancer{},
	"LoadBalancerListener":             Listener{},
	"LoadBalancerListenerRequest":      ListenerPorts{},
	"LoadBalancerBackend":              Backend{},
	"CreateLoadBalancerBackendRequest": CreateBackend{},
	"FloatingIPPool":                   FloatingIPPool{},
	"FloatingIP":                       FloatingIP{},
	"CreateFloatingIPRequest":          CreateFloatingIP{},
	"UpdateFloatingIPRequest":          UpdateFloatingIP{},
	"AttachFloatingIPRequest":          AttachFloatingIP{},
	"ResourceOperation":                Operation{},
}
