// SPDX-License-Identifier: GPL-2.0-only
package model

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
	"unraid-advanced-vm/internal/transfer"
)

func ID() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func Revision(parts ...string) string {
	b, _ := json.Marshal(parts)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type Bandwidth struct {
	Average int64 `json:"average" xml:"average,attr"`
	Peak    int64 `json:"peak" xml:"peak,attr"`
	Burst   int64 `json:"burst" xml:"burst,attr"`
	Floor   int64 `json:"floor" xml:"floor,attr"`
}
type StoragePort struct {
	Controller string `json:"controller"`
	Position   string `json:"position"`
}
type StorageController struct {
	ID    string   `json:"id"`
	Bus   string   `json:"bus"`
	Model string   `json:"model,omitempty"`
	PCI   string   `json:"pci,omitempty"`
	Free  []string `json:"free,omitempty"`
}
type OtherStorage struct {
	StoragePort
	Target string `json:"target"`
	Bus    string `json:"bus"`
	Source string `json:"source"`
	Kind   string `json:"kind"`
}
type Disk struct {
	DisplaySource string `json:"displaySource,omitempty"`
	StoragePort
	HotplugSlot  bool   `json:"hotplugSlot"`
	OfflineGrow  bool   `json:"offlineGrow,omitempty"`
	Simple       bool   `json:"-"`
	Address      string `json:"address"`
	Detachable   bool   `json:"detachable"`
	DetachReason string `json:"detachReason,omitempty"`
	Fingerprint  string `json:"-"`

	IOLimits map[string]int64 `json:"ioLimits"`
	IOGroup  string           `json:"ioGroup,omitempty"`

	Target       string   `json:"target"`
	Source       string   `json:"source"`
	Format       string   `json:"format"`
	Bus          string   `json:"bus"`
	ReadOnly     bool     `json:"readOnly"`
	Backing      bool     `json:"backing"`
	Capacity     int64    `json:"capacity"`
	BackingFiles []string `json:"backingFiles,omitempty"`
	ChainKnown   bool     `json:"chainKnown"`
}
type NetworkInterface struct {
	Bond        bool   `json:"-"`
	Macvtap     bool   `json:"-"`
	Tap         bool   `json:"-"`
	LinkIndex   int    `json:"-"`
	Master      string `json:"master,omitempty"`
	Filtering   bool   `json:"filtering,omitempty"`
	AccessVLAN  bool   `json:"accessVLAN,omitempty"`
	DefaultPVID int    `json:"-"`
	HasMaster   bool   `json:"-"`
	Direct      bool   `json:"direct,omitempty"`
	VLAN        int    `json:"vlan,omitempty"`
	Parent      string `json:"parent,omitempty"`
	Name        string `json:"name"`
	MAC         string `json:"mac"`
	Index       int    `json:"index"`
	Bridge      bool   `json:"bridge"`
}
type Networks struct {
	Interfaces []NetworkInterface `json:"interfaces"`
}
type BridgePort struct {
	VLAN int    `json:"vlan"`
	Tap  string `json:"tap,omitempty"`
}
type NIC struct {
	Reconnectable    bool        `json:"reconnectable"`
	ReconnectReason  string      `json:"reconnectReason,omitempty"`
	HostTarget       string      `json:"-"`
	DirectMode       string      `json:"-"`
	HasVLAN          bool        `json:"-"`
	BridgePort       *BridgePort `json:"bridgePort,omitempty"`
	SourceEditReason string      `json:"sourceEditReason,omitempty"`
	HostDevice       string      `json:"hostDevice,omitempty"`
	Network          string      `json:"network,omitempty"`
	Address          string      `json:"address"`
	Detachable       bool        `json:"detachable"`
	DetachReason     string      `json:"detachReason,omitempty"`
	Fingerprint      string      `json:"-"`
	Inbound          *Bandwidth  `json:"inbound,omitempty"`
	Outbound         *Bandwidth  `json:"outbound,omitempty"`

	MAC    string `json:"mac"`
	Bridge string `json:"bridge"`
	Model  string `json:"model"`
	Link   string `json:"link"`
	Type   string `json:"type"`
}
type Capability struct {
	Available bool     `json:"available"`
	Modes     []string `json:"modes"`
	Reason    string   `json:"reason"`
}
type CPUTopology struct {
	Sockets  int `json:"sockets" xml:"sockets,attr"`
	Dies     int `json:"dies,omitempty" xml:"dies,attr"`
	Clusters int `json:"clusters,omitempty" xml:"clusters,attr"`
	Cores    int `json:"cores" xml:"cores,attr"`
	Threads  int `json:"threads" xml:"threads,attr"`
}
type CPUPin struct {
	ID     int    `json:"id"`
	CPUSet string `json:"cpuSet"`
}
type PCIAssignment struct {
	Address string `json:"address"`
	Managed bool   `json:"managed"`
	Source  string `json:"source"`
}
type OpticalDrive struct {
	StoragePort
	Target    string `json:"target"`
	Source    string `json:"source"`
	Bus       string `json:"bus"`
	Supported bool   `json:"supported"`
	Identity  string `json:"-"`
}
type Hotplug struct {
	Platform     bool   `json:"platform"`
	Agent        bool   `json:"agent"`
	SingleNode   bool   `json:"singleNode"`
	LimitKiB     int64  `json:"limitKiB"`
	Slots        int    `json:"slots"`
	Used         int    `json:"used"`
	CPUReason    string `json:"cpuReason"`
	MemoryReason string `json:"memoryReason"`
}
type Definition struct {
	NUMACells        []NUMACell          `json:"numaCells,omitempty"`
	NUMAReason       string              `json:"numaReason,omitempty"`
	Firmware         string              `json:"firmware,omitempty"`
	HardwareEditors  []HardwareGroup     `json:"hardwareEditors,omitempty"`
	BootReason       string              `json:"bootReason,omitempty"`
	USBAssignments   []string            `json:"usbAssignments,omitempty"`
	BootOrder        []string            `json:"bootOrder,omitempty"`
	BootChoices      []string            `json:"bootChoices,omitempty"`
	OtherStorage     []OtherStorage      `json:"otherStorage,omitempty"`
	Controllers      []StorageController `json:"controllers,omitempty"`
	StorageTargets   map[string][]string `json:"storageTargets,omitempty"`
	Hotplug          Hotplug             `json:"hotplug"`
	ConsolePort      int                 `json:"-"`
	Optical          []OpticalDrive      `json:"optical,omitempty"`
	RemoteProtocol   string              `json:"remoteProtocol,omitempty"`
	ConsoleProtocol  string              `json:"consoleProtocol,omitempty"`
	DiskHotplugSlots []string            `json:"diskHotplugSlots"`
	DiskSlots        []string            `json:"diskSlots"`
	DiskTargets      []string            `json:"diskTargets"`

	NICSlots          []string `json:"nicSlots"`
	NICTopologyReason string   `json:"nicTopologyReason,omitempty"`
	CPUShares         *int64   `json:"cpuShares,omitempty"`
	CPUQuota          *int64   `json:"cpuQuota,omitempty"`
	CPUPeriod         *int64   `json:"cpuPeriod,omitempty"`

	CPUMode      string          `json:"cpuMode,omitempty"`
	CPUModel     string          `json:"cpuModel,omitempty"`
	Topology     *CPUTopology    `json:"topology,omitempty"`
	CPUSet       string          `json:"cpuSet,omitempty"`
	VCPUPins     []CPUPin        `json:"vcpuPins"`
	EmulatorPin  string          `json:"emulatorPin,omitempty"`
	IOThreadPins []CPUPin        `json:"ioThreadPins"`
	PCIDevices   []PCIAssignment `json:"pciDevices"`

	IOThreads         []int  `json:"ioThreads"`
	VCPUs             int    `json:"vcpus"`
	MaxVCPUs          int    `json:"maxVcpus"`
	MemoryKiB         int64  `json:"memoryKiB"`
	MaxMemoryKiB      int64  `json:"maxMemoryKiB"`
	Balloon           bool   `json:"balloon"`
	BalloonModel      string `json:"balloonModel,omitempty"`
	MemoryStatsPeriod uint32 `json:"memoryStatsPeriod,omitempty"`
	Disks             []Disk `json:"disks"`
	NICs              []NIC  `json:"nics"`
	Machine           string `json:"machine"`
	NVRAM             string `json:"nvram"`
	TPM               bool   `json:"tpm"`
	HostDevices       int    `json:"hostDevices"`
}

// BackupProfile covers the saved XML. Storage ownership, available space and
// guest readiness are checked again when a scheduled capture actually runs.
type BackupProfile struct {
	Full        bool `json:"full"`
	Live        bool `json:"live"`
	Incremental bool `json:"incremental"`
	LiveVM      bool `json:"liveVM"`
}

type VM struct {
	BackupProfile      *BackupProfile        `json:"backupProfile,omitempty"`
	HostMemoryMiB      int64                 `json:"hostMemoryMiB,omitempty"`
	HostAvailableMiB   int64                 `json:"hostAvailableMiB,omitempty"`
	Title              string                `json:"title,omitempty"`
	WebUI              string                `json:"-"`
	HasWebUI           bool                  `json:"hasWebUI,omitempty"`
	DiskDeviceRevision string                `json:"diskDeviceRevision,omitempty"`
	UptimeSeconds      *uint64               `json:"uptimeSeconds,omitempty"`
	Description        string                `json:"description,omitempty"`
	NativeAutostart    *bool                 `json:"nativeAutostart,omitempty"`
	UUID               string                `json:"uuid"`
	Error              string                `json:"error,omitempty"`
	Name               string                `json:"name"`
	State              string                `json:"state"`
	Revision           string                `json:"revision"`
	Active             *Definition           `json:"active,omitempty"`
	Saved              Definition            `json:"saved"`
	Capabilities       map[string]Capability `json:"capabilities"`
	ActiveXML          string                `json:"-"`
	SavedXML           string                `json:"-"`
}

// Disk attachment reviews ignore only the live balloon observation.
func (vm VM) RevisionFor(change Change) string {
	if vm.DiskDeviceRevision != "" && (change.Kind == "disk.attach" || change.Kind == "disk.detach") {
		return vm.DiskDeviceRevision
	}
	return vm.Revision
}

type Change struct {
	LinkState   string `json:"linkState,omitempty"`
	CapacityMiB int64  `json:"capacityMiB,omitempty"`
	NetworkType string `json:"networkType,omitempty"`
	AccessVLAN  int    `json:"accessVLAN,omitempty"`
	Format      string `json:"format,omitempty"`

	VMID   string `json:"vmId"`
	Kind   string `json:"kind"`
	Mode   string `json:"mode"`
	Target string `json:"target"`
	Value  string `json:"value"`
	Extra  string `json:"extra,omitempty"`
}
type ScopeValue struct {
	Value    string `json:"value"`
	Extra    string `json:"extra,omitempty"`
	Observed string `json:"observed,omitempty"`
}
type Plan struct {
	BeforeScopes map[string]ScopeValue `json:"beforeScopes"`

	ID        string            `json:"id"`
	Change    Change            `json:"change"`
	Revision  string            `json:"revision"`
	Expires   time.Time         `json:"expires"`
	Summary   string            `json:"summary"`
	Resources []string          `json:"resources"`
	Before    map[string]string `json:"before"`
}
type Job struct {
	// MaintenanceTimes holds the last observed time of each milestone per guest.
	// Unix milliseconds keep the maximum-size journal record bounded.
	MaintenanceTimes map[string]map[string]int64 `json:"maintenanceTimes,omitempty"`
	MaintenanceNext  string                      `json:"maintenanceNext,omitempty"`
	NotStarted       []string                    `json:"notStarted,omitempty"`
	CopyVerifiedAt   *time.Time                  `json:"copyVerifiedAt,omitempty"`
	Transfer         *transfer.Snapshot          `json:"transfer,omitempty"`
	ID               string                      `json:"id"`
	Key              string                      `json:"-"`
	Plan             Plan                        `json:"plan"`
	State            string                      `json:"state"`
	Stage            string                      `json:"stage"`
	Code             string                      `json:"code,omitempty"`
	Message          string                      `json:"message,omitempty"`
	Created          time.Time                   `json:"created"`
	Updated          time.Time                   `json:"updated"`
	LiveVerified     bool                        `json:"liveVerified"`
	SavedVerified    bool                        `json:"savedVerified"`
}

func (j *Job) NoteMaintenance(vm, event string, at time.Time) {
	if j.MaintenanceTimes == nil {
		j.MaintenanceTimes = map[string]map[string]int64{}
	}
	if j.MaintenanceTimes[vm] == nil {
		j.MaintenanceTimes[vm] = map[string]int64{}
	}
	j.MaintenanceTimes[vm][event] = at.UnixMilli()
}

func (j Job) Terminal() bool {
	return j.State == "succeeded" || j.State == "failed" || j.State == "cancelled"
}
