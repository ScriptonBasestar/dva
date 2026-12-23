package config

// ===== Tier 1: Core =====

// ComposePluginConfig holds Docker Compose plugin settings.
//
// No profiles field: profiles are execution intent, so they live on config.PlanEntry. This path
// is not profile-blind — `dva compose infra --profile rust logs` passes them through — only
// profile-undeclarable; a field here would also have to be read at the two
// execComposePassthroughForEntry call sites in internal/cli/compose.go, which pass nil today.
type ComposePluginConfig struct {
	Files       []string                    `yaml:"files"`
	ProjectName string                      `yaml:"project_name"`
	Command     string                      `yaml:"command"`
	Method      string                      `yaml:"method"`
	UpOptions   []string                    `yaml:"up_options"`
	Tags        []string                    `yaml:"tags"`
	Services    map[string]ServiceTagConfig `yaml:"services"`
}

// ProcessPluginConfig holds local process plugin settings.
type ProcessPluginConfig struct {
	Command      string `yaml:"command"`
	Dir          string `yaml:"dir"`
	ReadyTimeout int    `yaml:"ready_timeout"`
	StopTimeout  int    `yaml:"stop_timeout"` // seconds to wait for exit after SIGTERM; 0 uses the default
}

// ScriptPluginConfig holds shell script plugin settings.
type ScriptPluginConfig struct {
	Up   string `yaml:"up"`
	Down string `yaml:"down"`
	Stop string `yaml:"stop"`
}

// DockerPluginConfig holds standalone docker container settings.
type DockerPluginConfig struct {
	Image   string            `yaml:"image"`
	Name    string            `yaml:"name"`
	Ports   []string          `yaml:"ports"`
	Volumes []string          `yaml:"volumes"`
	Env     map[string]string `yaml:"env"`
	Options []string          `yaml:"options"`
}

// KubectlPluginConfig holds kubectl apply settings.
type KubectlPluginConfig struct {
	Manifests  []string `yaml:"manifests"`
	Namespace  string   `yaml:"namespace"`
	Context    string   `yaml:"context"`
	Kubeconfig string   `yaml:"kubeconfig"`
}

// HelmPluginConfig holds Helm chart deployment settings.
type HelmPluginConfig struct {
	Chart     string            `yaml:"chart"`
	Release   string            `yaml:"release"`
	Namespace string            `yaml:"namespace"`
	Context   string            `yaml:"context"`
	Values    []string          `yaml:"values"`
	Set       map[string]string `yaml:"set"`
}

// ===== Tier 2: Extended =====

// KustomizePluginConfig holds kustomize overlay settings.
type KustomizePluginConfig struct {
	Dir       string `yaml:"dir"`
	Namespace string `yaml:"namespace"`
	Context   string `yaml:"context"`
}

// TiltPluginConfig holds Tilt local dev settings.
type TiltPluginConfig struct {
	Dir  string   `yaml:"dir"`
	Args []string `yaml:"args"`
}

// SkaffoldPluginConfig holds Skaffold pipeline settings.
type SkaffoldPluginConfig struct {
	Config  string   `yaml:"config"`
	Profile string   `yaml:"profile"`
	Args    []string `yaml:"args"`
}

// PodmanComposePluginConfig holds podman-compose settings.
type PodmanComposePluginConfig struct {
	Files       []string `yaml:"files"`
	ProjectName string   `yaml:"project_name"`
}

// VagrantPluginConfig holds Vagrant VM settings.
type VagrantPluginConfig struct {
	Dir     string `yaml:"dir"`
	Machine string `yaml:"machine"`
}

// ===== Tier 3: Niche =====

// SAMPluginConfig holds AWS SAM local settings.
type SAMPluginConfig struct {
	Template string   `yaml:"template"`
	Port     int      `yaml:"port"`
	Args     []string `yaml:"args"`
}

// ServerlessPluginConfig holds serverless-offline settings.
type ServerlessPluginConfig struct {
	Dir  string   `yaml:"dir"`
	Port int      `yaml:"port"`
	Args []string `yaml:"args"`
}

// MultipassPluginConfig holds Multipass VM settings.
type MultipassPluginConfig struct {
	Name      string `yaml:"name"`
	Image     string `yaml:"image"`
	CPUs      int    `yaml:"cpus"`
	Memory    string `yaml:"memory"`
	Disk      string `yaml:"disk"`
	CloudInit string `yaml:"cloud_init"`
}
