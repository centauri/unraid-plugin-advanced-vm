// SPDX-License-Identifier: GPL-2.0-only
interface Boot {
  locale?: string;
  consoles?: { browser: boolean; remote: boolean; rdp: boolean };
  csrf: string;
  host?: string;
  catalog: Record<string, string>;
  view?: string;
}
declare global {
  interface Window {
    AVM: Boot;
  }
}
export type StorageController = {
  id: string;
  bus: string;
  model?: string;
  pci?: string;
  free?: string[];
};
export type OtherStorage = {
  controller?: string;
  position?: string;
  target: string;
  bus: string;
  source: string;
  kind: string;
};
export type HardwareGroup = {
  key: string;
  title: string;
  help: string;
  reason?: string;
  offline: boolean;
  fields: {
    key: string;
    label: string;
    value: string;
    choices?: string[];
    minimum?: number;
    maximum?: number;
  }[];
};
export type Definition = {
  firmware?: string;
  numaCells?: { cpus: string; memoryMiB: number }[];
  numaReason?: string;
  hardwareEditors?: HardwareGroup[];
  bootReason?: string;
  usbAssignments?: string[];
  bootOrder?: string[];
  bootChoices?: string[];
  otherStorage?: OtherStorage[];
  controllers?: StorageController[];
  storageTargets?: Record<string, string[]>;
  hotplug?: {
    platform: boolean;
    agent: boolean;
    singleNode: boolean;
    limitKiB: number;
    slots: number;
    used: number;
    cpuReason: string;
    memoryReason: string;
  };
  optical?: {
    controller?: string;
    position?: string;
    target: string;
    source: string;
    bus: string;
    supported: boolean;
  }[];
  remoteProtocol?: string;
  consoleProtocol?: string;
  diskHotplugSlots?: string[];
  diskSlots?: string[];
  diskTargets?: string[];
  nicSlots?: string[];
  nicTopologyReason?: string;
  cpuShares?: number;
  cpuQuota?: number;
  cpuPeriod?: number;
  cpuMode?: string;
  cpuModel?: string;
  topology?: {
    sockets: number;
    dies?: number;
    clusters?: number;
    cores: number;
    threads: number;
  };
  cpuSet?: string;
  vcpuPins?: { id: number; cpuSet: string }[];
  emulatorPin?: string;
  ioThreadPins?: { id: number; cpuSet: string }[];
  pciDevices?: { address: string; managed: boolean; source: string }[];

  ioThreads?: number[];
  vcpus: number;
  maxVcpus: number;
  memoryKiB: number;
  maxMemoryKiB: number;
  machine: string;
  nvram: string;
  tpm: boolean;
  balloon: boolean;
  balloonModel?: string;
  memoryStatsPeriod?: number;
  hostDevices: number;
  disks: Disk[];
  nics: NIC[];
};
export type Disk = {
  displaySource?: string;
  controller?: string;
  position?: string;
  hotplugSlot?: boolean;
  offlineGrow?: boolean;
  address?: string;
  detachable?: boolean;
  detachReason?: string;
  ioLimits?: Record<string, number>;
  ioGroup?: string;
  target: string;
  source: string;
  format: string;
  bus: string;
  readOnly: boolean;
  backing: boolean;
  capacity?: number;
  chainKnown?: boolean;
};
export type Bandwidth = {
  average: number;
  peak: number;
  burst: number;
  floor: number;
};
export type NIC = {
  reconnectable?: boolean;
  reconnectReason?: string;
  sourceEditReason?: string;
  bridgePort?: { vlan: number; tap?: string };
  hostDevice?: string;
  network?: string;
  address?: string;
  detachable?: boolean;
  detachReason?: string;
  mac: string;
  bridge: string;
  model: string;
  link: string;
  type?: string;
  inbound?: Bandwidth;
  outbound?: Bandwidth;
};
export type Networks = {
  interfaces: {
    name: string;
    mac: string;
    index: number;
    bridge: boolean;
    filtering?: boolean;
    accessVLAN?: boolean;
    master?: string;
    direct?: boolean;
    vlan?: number;
    parent?: string;
  }[];
};
export type Change = {
  linkState?: "up" | "down";
  capacityMiB?: number;
  networkType?: "bridge" | "direct";
  accessVLAN?: number;
  format?: string;
  vmId: string;
  kind: string;
  mode: string;
  target: string;
  value: string;
  extra?: string;
};
export type Plan = {
  before: Record<string, string>;
  id: string;
  expires: string;
  change: Change;
  beforeScopes: Record<
    string,
    { value: string; extra?: string; observed?: string }
  >;
};
export type Capability = {
  available: boolean;
  modes: string[] | null;
  reason: string;
};
export type VM = {
  backupProfile?: { full: boolean; live: boolean; incremental: boolean; liveVM: boolean };
  hostMemoryMiB?: number;
  hostAvailableMiB?: number;
  hasWebUI?: boolean;
  title?: string;
  diskDeviceRevision?: string;
  uptimeSeconds?: number;
  description?: string;
  nativeAutostart?: boolean;
  error?: string;
  uuid: string;
  name: string;
  state: string;
  revision: string;
  active?: Definition;
  saved: Definition;
  capabilities: Record<string, Capability>;
};
export type BackupSchedule = {
  windowMinutes?: number;
  maxAgeDays?: number;
  check?: string;
  destination?: string;
  group?: string;
  groupId?: string;
  keep?: number;
  capture?: string;
  vmId: string;
  enabled: boolean;
  time: string;
  timezone: string;
  weekdays: number[];
};
export type Settings = {
  restoreTestSchedules?: BackupSchedule[];
  copySchedules?: BackupSchedule[];
  backupTargets?: import("./backup-targets").BackupTarget[];
  receiveBackupCopies?: boolean;
  hosts?: import("./hosts").Peer[];
  startupRules?: Record<
    string,
    {
      after: string[];
      ready: string;
      address?: string;
      timeout: number;
      onArrayStart?: boolean;
    }
  >;
  bitLockerVMs?: Record<string, boolean>;
  backupShutdownSeconds?: Record<string, number>;
  retainBackups?: Record<string, number>;
  incrementalRetention?: Record<
    string,
    { keepChains: number; baseEvery: number }
  >;
  backupSchedules?: BackupSchedule[];
  snapshotSchedules?: BackupSchedule[];
  revision?: string;
  version: number;
  enabled: boolean;
  allowChanges: boolean;
  stateDirectory: string;
  historyDirectory?: string;
  backupDirectory?: string;
  restoreDirectory?: string;
  transferDirectory?: string;
  templateDirectory?: string;
  instanceDirectory?: string;
  monitoring: boolean;
  historyFlushHours?: number;
  sampleSeconds: number;
  logging: boolean;
  history: boolean;
  notifications: boolean;
  organization: Record<
    string,
    { group: string; tags: string[]; notes?: string }
  >;
};
export type Transfer = {
  phase: string; totalBytes: number; phaseBytes: number; sentBytes: number;
  receivedBytes: number; verifiedBytes: number; elapsedSeconds: number;
  bytesPerSecond?: number; remainingSeconds?: number;
};
export type Job = {
  maintenanceTimes?: Record<string, Record<string, number>>;
  maintenanceNext?: string;
  notStarted?: string[];
  transfer?: Transfer;
  created?: string;
  id: string;
  updated?: string;
  state: string;
  stage: string;
  message: string;
  code: string;
  plan: {
    id?: string;
    resources?: string[];
    before?: Record<string, string>;
    change: {
      extra?: string;
      capacityMiB?: number;
      vmId: string;
      kind: string;
      mode?: string;
      target?: string;
      value?: string;
    };
  };
  liveVerified: boolean;
  savedVerified: boolean;
};

export {};

export type HostHardware = {
  at: string;
  cpus: {
    id: number;
    online: boolean | null;
    socket: number | null;
    core: number | null;
    siblings: string;
  }[];
  pci: {
    address: string;
    vendor: string;
    device: string;
    class: string;
    driver: string;
    group: number | null;
  }[];
  warnings: string[];
};

export interface SnapshotInventory {
  vmMissing?: boolean;
  writable?: boolean;
  ownedName?: string;
  managedNames?: string[];
  vmId: string;
  vmRevision: string;
  revision: string;
  observedAt: string;
  complete: boolean;
  warnings: string[];
  entries: {
    id: string;
    managedId?: string;
    name: string;
    description: string;
    parent?: string;
    source: string;
    identity: string;
    created?: string;
    state: string;
    capture: string;
    recognized: boolean;
    warnings: string[];
    files: {
      path: string;
      target?: string;
      role: string;
      format?: string;
      available: boolean;
      fileBytes?: number;
      allocatedBytes?: number;
      usedByVM: string[];
    }[];
  }[];
}
