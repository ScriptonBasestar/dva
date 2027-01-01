package cli

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/ScriptonBasestar/dva/internal/runner"
)

var manifestFormat string

var manifestCmd = &cobra.Command{
	Use:   "manifest",
	Short: "Output the structured command manifest in JSON/YAML (for LLMs)",
	Long: `Print a structured document describing this project's runnable surface: static
built-in commands with their flags, every interaction command from dva.yml's
interaction: section (including ones imported from subprojects), declared plans, stack
runners, health checks, and the effective default_plan together with why it was chosen.

This is the machine-readable twin of 'dva ls' — the same underlying data, shaped for a
program (or an LLM) to consume rather than for a human to scan a table. See USAGE.md's
"manifest" section.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		c := mustLoadConfig()
		manifest := buildManifest(c)

		switch manifestFormat {
		case "yaml":
			return output.PrintYAML(manifest)
		default:
			return output.PrintJSON(manifest)
		}
	},
}

func init() {
	registerFormat(manifestCmd, &manifestFormat, "json", "Output format (json, yaml)")
}

type Manifest struct {
	DvaVersion    string   `json:"dva_version" yaml:"dva_version"`
	SchemaVersion string   `json:"schema_version" yaml:"schema_version"`
	GeneratedAt   string   `json:"generated_at" yaml:"generated_at"`
	ConfigFile    string   `json:"config_file" yaml:"config_file"`
	ProjectDir    string   `json:"project_dir" yaml:"project_dir"`
	ComposeFiles  []string `json:"compose_files,omitempty" yaml:"compose_files,omitempty"`
	EnvKeys       []string `json:"environment_keys,omitempty" yaml:"environment_keys,omitempty"`
	// DefaultPlan is the effective selection used by bare lifecycle commands. It
	// is omitted when no plan can be selected unambiguously; DefaultPlanSource
	// remains present so machine consumers can distinguish that from a missing
	// field in an older manifest.
	DefaultPlan       string `json:"default_plan,omitempty" yaml:"default_plan,omitempty"`
	DefaultPlanSource string `json:"default_plan_source" yaml:"default_plan_source"`
	// GlobalFlags are the root persistent flags (--debug, --dry-run, --json, …), listed
	// once rather than on every command (TASK-151). Derived from cobra; a new persistent
	// flag appears here without editing this table.
	GlobalFlags        []ManifestFlag                 `json:"global_flags" yaml:"global_flags"`
	StaticCommands     map[string]ManifestCmd         `json:"static_commands" yaml:"static_commands"`
	DynamicCommands    map[string]ManifestDynCmd      `json:"dynamic_commands" yaml:"dynamic_commands"`
	Runners            map[string]ManifestRunner      `json:"runners" yaml:"runners"`
	Plans              map[string]ManifestPlan        `json:"plans,omitempty" yaml:"plans,omitempty"`
	Subprojects        map[string]ManifestSubproject  `json:"subprojects,omitempty" yaml:"subprojects,omitempty"`
	HealthChecks       map[string]ManifestHealthCheck `json:"health_checks,omitempty" yaml:"health_checks,omitempty"`
	SecretTargets      map[string]config.SecretTarget `json:"secret_targets,omitempty" yaml:"secret_targets,omitempty"`
	Jobs               map[string]config.JobConfig    `json:"jobs,omitempty" yaml:"jobs,omitempty"`
	CIProfiles         map[string]config.CIProfile    `json:"ci_profiles,omitempty" yaml:"ci_profiles,omitempty"`
	CIContract         string                         `json:"ci_contract,omitempty" yaml:"ci_contract,omitempty"`
	CIContractRevision string                         `json:"ci_contract_revision,omitempty" yaml:"ci_contract_revision,omitempty"`
	CIEntrypoints      []string                       `json:"ci_required_entrypoints,omitempty" yaml:"ci_required_entrypoints,omitempty"`
	CIEntrypointInfo   []config.StandardCIEntrypoint  `json:"ci_entrypoints,omitempty" yaml:"ci_entrypoints,omitempty"`
	CIChecks           []string                       `json:"ci_checks,omitempty" yaml:"ci_checks,omitempty"`
	ConfigFreshness    configFreshness                `json:"config_freshness" yaml:"config_freshness"`
}

// ManifestFlag is one flag: name + type + description. Per-command options stay a
// name→usage map for historical consumers; global flags use an explicit type because
// bool vs string matters to agents choosing argv shapes (TASK-151).
type ManifestFlag struct {
	Name        string `json:"name" yaml:"name"`
	Type        string `json:"type" yaml:"type"`
	Description string `json:"description" yaml:"description"`
}

// ManifestHealthCheck describes a health check in the manifest.
type ManifestHealthCheck struct {
	Type         string `json:"type" yaml:"type"`
	URL          string `json:"url,omitempty" yaml:"url,omitempty"`
	Address      string `json:"address,omitempty" yaml:"address,omitempty"`
	Command      string `json:"command,omitempty" yaml:"command,omitempty"`
	Start        string `json:"start,omitempty" yaml:"start,omitempty"`
	StartHint    string `json:"start_hint,omitempty" yaml:"start_hint,omitempty"`
	ReadyTimeout int    `json:"ready_timeout,omitempty" yaml:"ready_timeout,omitempty"`
	// StartUnreachable is set when Start and/or StartHint is declared. Plans do
	// not run top-level health checks, so their start fields never execute.
	// Presence of the field (true) is the signal — omitempty drops false so a
	// consumer can detect dead start without reading description text. Start
	// and StartHint stay published so the mark can be contrasted with what was
	// configured; a consumer that treats Start as runnable without checking
	// this field still has the same defect this mark fixes. TASK-179.
	StartUnreachable bool `json:"start_unreachable,omitempty" yaml:"start_unreachable,omitempty"`
	// StartUnreachableReason carries the same sentence shape as
	// warnUnreachableHealthChecks so the machine-readable surface and validate
	// state one reason, not two. Set only when StartUnreachable is true.
	StartUnreachableReason string `json:"start_unreachable_reason,omitempty" yaml:"start_unreachable_reason,omitempty"`
}

type ManifestSubproject struct {
	SecretTargets map[string]config.SecretTarget `json:"secret_targets,omitempty" yaml:"secret_targets,omitempty"`
	Jobs          map[string]config.JobConfig    `json:"jobs,omitempty" yaml:"jobs,omitempty"`
	Path          string                         `json:"path" yaml:"path"`
	ExcludeTags   []string                       `json:"exclude_tags,omitempty" yaml:"exclude_tags,omitempty"`
	Commands      map[string]ManifestDynCmd      `json:"commands,omitempty" yaml:"commands,omitempty"`
}

type ManifestCmd struct {
	Effects     []string               `json:"effects,omitempty" yaml:"effects,omitempty"`
	Description string                 `json:"description" yaml:"description"`
	Type        string                 `json:"type" yaml:"type"`
	Options     map[string]string      `json:"options,omitempty" yaml:"options,omitempty"`
	Subcommands map[string]ManifestCmd `json:"subcommands,omitempty" yaml:"subcommands,omitempty"`
	// CanonicalName names the invocation this entry is a compatibility route for, e.g. the
	// top-level "validate" entry carries "config validate". It is set only on the
	// compatibility side of a two-name pair; the canonical entry and every entry with no
	// second name omit it. A consumer that does not read this field still sees two correct,
	// independently valid entries — the same fail-open shape as ShadowedByBuiltin/Unroutable
	// on ManifestDynCmd. TASK-272 froze this representation; TASK-258 is the first of
	// TASK-256/TASK-258 to populate it, so schema_version moves 1.4 -> 1.5 here.
	CanonicalName string `json:"canonical_name,omitempty" yaml:"canonical_name,omitempty"`
}

type ManifestDynCmd struct {
	Description   string `json:"description,omitempty" yaml:"description,omitempty"`
	Command       string `json:"command,omitempty" yaml:"command,omitempty"`
	Runner        string `json:"runner" yaml:"runner"`
	Service       string `json:"service,omitempty" yaml:"service,omitempty"`
	Pod           string `json:"pod,omitempty" yaml:"pod,omitempty"`
	ComposeMethod string `json:"compose_method,omitempty" yaml:"compose_method,omitempty"`
	// UsageExample is omitempty because an unroutable key has no working invocation to
	// name. An empty string here would be read as "run `dva `" by a consumer that does not
	// special-case it; an absent field cannot be.
	UsageExample string `json:"usage_example,omitempty" yaml:"usage_example,omitempty"`
	// ShadowedByBuiltin names the static_commands entry that runs when the bare `dva <key>`
	// form is typed. Set only when the key is shadowed, so its presence is the signal; a
	// consumer must be able to detect this without reading the description or the usage string.
	ShadowedByBuiltin string `json:"shadowed_by_builtin,omitempty" yaml:"shadowed_by_builtin,omitempty"`
	// Unroutable names the reserved built-in that leaves this key reached by no invocation at
	// all. It is a separate state from ShadowedByBuiltin, not a variant of it: a shadowed key
	// still runs under `dva run <key>`, so a consumer that treats the two alike would keep
	// advertising a dead form. Set only when the condition holds — presence is the signal.
	//
	// Which built-in that is depends on where the entry sits, because the two scopes kill a
	// key for different reasons. Under dynamic_commands it is the reserved namespace prefix
	// (`compose:ps` → `compose`); under a subproject's commands it is the built-in the
	// child's own validator rejects the key over, which for a plain reserved key like
	// `status` is that key itself. Both are answers to one question — what does a consumer
	// name when it explains why there is no usage_example — so they share the field rather
	// than splitting it the way ShadowedByLiteralKey had to split from ShadowedByBuiltin:
	// that split was forced by ShadowedByBuiltin pointing INTO the static_commands table,
	// which a parent interaction key is absent from. This field points into no table.
	Unroutable string `json:"unroutable,omitempty" yaml:"unroutable,omitempty"`
	// UnroutableReason carries the same sentence `dva validate` and the load-time warning
	// print, so the machine-readable surface and the human one state one reason, not two.
	UnroutableReason string `json:"unroutable_reason,omitempty" yaml:"unroutable_reason,omitempty"`
	// ShadowedByLiteralKey names the parent interaction key (`<project>:<key>`) that the
	// colon form runs instead of this subproject entry. It is a third state, distinct from
	// both ShadowedByBuiltin and Unroutable: ShadowedByBuiltin names a static_commands entry
	// a consumer can resolve against that table, but a parent literal key is not one of those
	// entries, so reusing that field would send a consumer looking in the wrong place.
	//
	// It never pairs with Unroutable, but not because a subproject command has no unroutable
	// state — since TASK-342 it has one, when the child's own validator rejects the key. The
	// two are exclusive because subprojectUsage tests the rejection first and returns there:
	// a key no parent route reaches cannot also be described as losing the colon form to a
	// parent key. Set only when the condition holds; presence alone is the signal, the same
	// contract as its neighbours above.
	ShadowedByLiteralKey string `json:"shadowed_by_literal_key,omitempty" yaml:"shadowed_by_literal_key,omitempty"`
	// Owner names the subproject this command was imported from, or "root" for one
	// declared directly in this dva.yml (TASK-333). Always set — unlike every marker
	// field above, there is no absent-vs-empty distinction to signal, since every
	// command has exactly one owner.
	Owner string `json:"owner" yaml:"owner"`
	// Aliases lists every other top-level address this command is also reachable
	// under — today at most one, an import's `as:` name, beside its own canonical
	// "<subproject>/<key>" address. A second `as:` for the same child is unreachable:
	// subproject.go's canonical-name collision check refuses the repeated import
	// first. Populated only on the canonical entry, and only
	// when non-empty: the same presence-is-the-signal contract as
	// ShadowedByLiteralKey above. TASK-333.
	Aliases []string `json:"aliases,omitempty" yaml:"aliases,omitempty"`
	// AliasOf is Aliases' other side: the canonical address this entry is an alias
	// of. Set only on an alias entry — the canonical entry, and every command
	// reachable under exactly one address, omit it. TASK-333.
	AliasOf string `json:"alias_of,omitempty" yaml:"alias_of,omitempty"`
}

type ManifestRunner struct {
	Trigger     string `json:"trigger" yaml:"trigger"`
	Description string `json:"description" yaml:"description"`
}

// Shared flag descriptions for static_commands options (TASK-105).
//
// parseDvaFlags and parsePlanFlags consume these from the raw args rather than registering them on
// cobra, so `dva up --help` documents them in prose and the Flags: block shows only -h. They
// therefore cannot be derived from the flag set the way clean/provision/run's options are, and
// they are accepted by several commands each — naming them once here stops the five copies
// drifting the way the descriptions did before this task.
//
// Each string names the invocation form, because a consumer that only learns a flag exists still
// cannot tell whether it takes a value.
const (
	// optStackPathOnly qualifies the four selectors in stackPathOnlySelectorFlags on the
	// lifecycle commands. Without it the manifest was not wrong — the options exist and work
	// — but a reader could not tell that declaring a plan takes them away, which is the one
	// fact needed to predict whether an invocation runs. TASK-273.
	//
	// It says "rejected" where optVar below says "ignored", and the difference is not a
	// stylistic one: the two are mirror images. --var is plan-path-only and is silently
	// dropped off its path, while these four are whole-stack-path-only and answer
	// `unsupported plan flag` off theirs. Copying optVar's word across would replace one
	// missing fact with a false one. `dva up --help` already carries both forms and
	// distinguishes them the same way.
	optStackPathOnly = ". Whole-stack path only — rejected, not silently ignored, once a plan is named"

	optEnv        = "Use a named environment from the dva.yml environments section; takes a value (--env ENV, -E ENV)" + optStackPathOnly
	optTag        = "Include only lifecycle entries matching any of the given tags; takes a value (--tag TAG[,TAG], -T TAG[,TAG])" + optStackPathOnly
	optExcludeTag = "Exclude lifecycle entries matching any of the given tags; takes a value (--exclude-tag TAG[,TAG])" + optStackPathOnly
	optVar        = "Override a plan variable; takes a KEY=VAL value (--var KEY=VAL). Plan path only — ignored when no plan is being run"
	optNoWait     = "Return without waiting for readiness"
	optForce      = "Compose only: pass --force-recreate; other plugins ignore it"
)

// fillStaticCommandOptions copies each cobra-registered flag into its command's options map.
//
// Eight root commands register local flags with cobra — clean, doctor, init, ls, manifest,
// provision, run and validate — and for those the manifest has no business restating the usage
// text by hand. run is the proof: its two hand-written entries had already drifted from cobra's
// wording ("Publish container ports to host" against "Publish container port(s) to host",
// "Show execution plan without running" against "Alias for --dry-run"), and five of the eight
// were not in the table at all.
//
// The rest are hand-parsed out of the raw args (see the const block above) and are written
// literally in the table, because there is no flag object to read them from.
//
// Persistent root flags (--debug, --dry-run, --json) and cobra's own --help are skipped
// per command — they apply to every command, so repeating them 27 times would say nothing.
// They are published once on Manifest.GlobalFlags instead (TASK-151).
//
// The obvious way to express "local flags only" is cobra's LocalFlags(), and it is wrong here:
// LocalFlags calls mergePersistentFlags, which copies the root's persistent set into the
// command's own FlagSet and leaves it there. The commands are package-level globals, so that
// edit outlives the call. It surfaced as TestRootValidateMatchesConfigValidate failing in the
// full suite while passing alone — after this ran, root `validate`.Flags() held --debug,
// --dry-run and --json and `config validate`.Flags() did not.
//
// Flags() performs no merge, so reading it and filtering against the root's persistent set is
// both side-effect free and order-independent.
// globalFlagsFromRoot lists every root persistent flag except --help, in name order.
// VisitAll is the source of truth — not a hand-written table — so a fourth persistent flag
// lands in the manifest without a manifest edit (TASK-151).
func globalFlagsFromRoot() []ManifestFlag {
	var flags []ManifestFlag
	rootCmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Name == "help" {
			return
		}
		flags = append(flags, ManifestFlag{
			Name:        f.Name,
			Type:        f.Value.Type(),
			Description: f.Usage,
		})
	})
	sort.Slice(flags, func(i, j int) bool { return flags[i].Name < flags[j].Name })
	return flags
}

func fillStaticCommandOptions(static map[string]ManifestCmd) {
	persistent := rootCmd.PersistentFlags()

	for _, c := range rootCmd.Commands() {
		entry, ok := static[c.Name()]
		if !ok {
			continue
		}
		static[c.Name()] = fillCommandOptions(c, entry, persistent)
	}
}

func fillCommandOptions(command *cobra.Command, entry ManifestCmd, persistent *pflag.FlagSet) ManifestCmd {
	command.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Name == "help" || persistent.Lookup(f.Name) != nil {
			return
		}
		if entry.Options == nil {
			entry.Options = map[string]string{}
		}
		entry.Options[f.Name] = f.Usage
	})
	for _, child := range command.Commands() {
		subcommand, ok := entry.Subcommands[child.Name()]
		if !ok {
			continue
		}
		entry.Subcommands[child.Name()] = fillCommandOptions(child, subcommand, persistent)
	}
	return entry
}

// fillStaticCommandDescriptions copies each command's cobra Short into its manifest entry.
//
// Description used to be a second, hand-written string per command, and the two drifted exactly
// as two hand-maintained copies of one fact do. Of the original 13 entries, `version` was the
// only one whose text still matched its Short; the other 12 paraphrased it, and two of those had
// gone stale rather than merely reworded — `up` and `down` still described compose containers
// after plans became the primary object, so the manifest did not contain the word "plan" while
// `dva up --help` led with it.
//
// Deriving removes the class instead of correcting the 12 instances: there is now one string to
// edit per command, and `dva <cmd> --help` and the manifest cannot disagree.
//
// The two Init calls are what cobra's Execute() does before dispatching. `help` and `completion`
// are registered there rather than by an AddCommand call, so without them those two entries would
// derive an empty description. Both are idempotent, so calling them here costs nothing on the
// production path, where Execute() has already run them.
//
// An entry naming a command that does not exist keeps an empty description rather than being
// dropped, so it stays visible: TestEveryStaticCommandCarriesAType fails on the empty string and
// TestStaticCommandsCoverEveryRootCommand names it as a phantom.
func fillStaticCommandDescriptions(static map[string]ManifestCmd) {
	rootCmd.InitDefaultHelpCmd()
	rootCmd.InitDefaultCompletionCmd()

	for _, c := range rootCmd.Commands() {
		entry, ok := static[c.Name()]
		if !ok {
			continue
		}
		static[c.Name()] = fillCommandDescriptions(c, entry)
	}
}

func fillCommandDescriptions(command *cobra.Command, entry ManifestCmd) ManifestCmd {
	entry.Description = command.Short
	for _, child := range command.Commands() {
		subcommand, ok := entry.Subcommands[child.Name()]
		if !ok {
			continue
		}
		entry.Subcommands[child.Name()] = fillCommandDescriptions(child, subcommand)
	}
	return entry
}

func buildManifest(c *config.Config) *Manifest {
	m := &Manifest{
		DvaVersion: config.Version,
		// Schema 1.13 adds the optional profile admission mode; 1.14 adds the
		// optional admission cores; 1.15 adds standard CI entrypoint metadata;
		// 1.16 adds deterministic config freshness evidence.
		SchemaVersion:     "1.16",
		ConfigFreshness:   buildConfigFreshness(c),
		GeneratedAt:       time.Now().Format(time.RFC3339),
		ConfigFile:        c.FilePath(),
		ProjectDir:        c.FileDir(),
		ComposeFiles:      c.AllComposeFiles(),
		DefaultPlan:       c.DefaultPlan(),
		DefaultPlanSource: c.DefaultPlanSource(),
		// StaticCommands must name every command registered on rootCmd — this document's own doc
		// comment says the audience is an LLM, and an agent that reads a subset concludes the
		// missing commands do not exist. It was a hand-copied 13 of 27 until TASK-096.
		//
		// It stays a literal rather than a walk over rootCmd.Commands() because Type and Options
		// have no cobra equivalent (GroupID is 5 coarse groups against 8 types here), and a walk
		// would still need this table for them. TestStaticCommandsCoverEveryRootCommand is what
		// actually stops the drift; the derivation would not have.
		//
		// Description is not here: fillStaticCommandDescriptions below copies it from each
		// command's own cobra Short. Options for clean, provision and run are not here either —
		// their flags are registered on cobra, so fillStaticCommandOptions derives them. What
		// remains is the hand-parsed set, which has no cobra flag to derive from. See both
		// functions for why (TASK-105).
		StaticCommands: map[string]ManifestCmd{
			"resource": {Type: "config", Subcommands: map[string]ManifestCmd{
				"run":    {Type: "mutation", Effects: []string{"local_write:resource_state", "process_start"}},
				"status": {Type: "query"},
			}},
			"secret": {Type: "config", Subcommands: map[string]ManifestCmd{
				"push":   {Type: "mutation", Effects: []string{"remote_write:secrets", "local_write:receipt"}},
				"edit":   {Type: "mutation", Effects: []string{"local_write:encrypted_source", "interactive:editor"}},
				"reseal": {Type: "mutation", Effects: []string{"local_write:encrypted_source"}},
			}},
			"job": {Type: "config", Subcommands: map[string]ManifestCmd{
				"run":    {Type: "mutation", Effects: []string{"remote_write:workflow_dispatch", "remote_write:secrets_if_with_secrets", "local_write:receipt"}},
				"status": {Type: "query", Effects: []string{"remote_read", "local_write:receipt"}},
				"resume": {Type: "query", Effects: []string{"remote_read", "local_write:receipt"}},
				"verify": {Type: "query", Effects: []string{"remote_read", "local_write:receipt"}},
			}},
			"compare": {Type: "config", Subcommands: map[string]ManifestCmd{
				"up":     {Type: "mutation", Effects: []string{"local_write:snapshot_checkout", "local_write:compare_record", "process_start"}},
				"status": {Type: "query"},
				"down":   {Type: "mutation", Effects: []string{"local_write:snapshot_checkout", "local_write:compare_record", "process_stop"}},
			}},
			"tracker": {Type: "config", Subcommands: map[string]ManifestCmd{
				"check": {Type: "query", Effects: []string{"remote_read", "process_start"}},
				"preview": {Type: "config", Subcommands: map[string]ManifestCmd{
					"ci":       {Type: "query"},
					"validate": {Type: "query"},
					"doctor":   {Type: "query", Effects: []string{"process_start"}},
				}},
			}},
			"ci": {Type: "config", Subcommands: map[string]ManifestCmd{
				"status": {Type: "query"},
				"logs":   {Type: "query"},
				"queue": {Type: "config", Subcommands: map[string]ManifestCmd{
					"list":      {Type: "query"},
					"show":      {Type: "query"},
					"result":    {Type: "query"},
					"explain":   {Type: "query"},
					"summary":   {Type: "query"},
					"shadow":    {Type: "query"},
					"window":    {Type: "query"},
					"classify":  {Type: "query"},
					"cancel":    {Type: "mutation", Effects: []string{"local_write:queue_requests"}},
					"clear":     {Type: "mutation", Effects: []string{"local_write:queue_requests", "interactive:confirmation"}},
					"prune":     {Type: "mutation", Effects: []string{"local_write:queue_requests"}},
					"supersede": {Type: "mutation", Effects: []string{"local_write:queue_requests", "process_stop"}},
					"drain":     {Type: "mutation", Effects: []string{"local_write:queue_requests", "local_write:ci_receipts", "local_write:git_worktree", "process_start"}},
				}},
			}},
			"run": {Type: "dynamic_router"},
			"ls":  {Type: "query"},
			// Bare `dva target` only lists; `dva target <id> <verb>` runs that verb in the target, so
			// it routes like run rather than declaring effects of its own.
			"target": {Type: "dynamic_router"},
			// compose, ktl and logs take no flags of their own; their --help Flags: block is
			// just -h. Measured, not assumed — the task that filed this counted the two global
			// flags and --help as three per-command flags.
			"compose": {Type: "passthrough"},
			"up": {
				Type: "compose_shortcut",
				Options: map[string]string{
					"force":       optForce,
					"no-wait":     optNoWait,
					"env":         optEnv,
					"tag":         optTag,
					"exclude-tag": optExcludeTag,
					"var":         optVar,
				},
			},
			"down": {
				Type: "compose_shortcut",
				Options: map[string]string{
					"volumes": "Also remove volumes (--volumes, -v)",
					"purge":   "Also remove named volumes, locally built images and provision markers (--purge; asks for confirmation)",
					// On down, --force only waives the --purge confirmation
					// (plan_lifecycle.go) — it is not compose --force-recreate.
					"force":       "Skip the --purge confirmation prompt",
					"env":         optEnv,
					"tag":         optTag,
					"exclude-tag": optExcludeTag,
					"var":         optVar,
				},
			},
			"stop": {
				Type: "compose_shortcut",
				Options: map[string]string{
					"env":         optEnv,
					"tag":         optTag,
					"exclude-tag": optExcludeTag,
					"var":         optVar,
				},
			},
			"build":     {Type: "compose_shortcut"},
			"provision": {Type: "lifecycle"},
			// canonical_name: TASK-257 decided "dva config validate" is the documentation
			// canonical route; this top-level entry is the visible, behavior-identical
			// compatibility shortcut (validate_alias.go), so it names its canonical form.
			// The config.validate subcommand entry below is the canonical side and omits it.
			"validate": {Type: "config", CanonicalName: "config validate"},
			"manifest": {Type: "meta"},
			"kubectl":  {Type: "passthrough"},
			"ktl":      {Type: "passthrough", CanonicalName: "kubectl"},
			"version":  {Type: "info"},

			"ssh":  {Type: "lifecycle"},
			"logs": {Type: "compose_shortcut"},
			"restart": {
				Type: "compose_shortcut",
				Options: map[string]string{
					"no-wait":     optNoWait,
					"env":         optEnv,
					"tag":         optTag,
					"exclude-tag": optExcludeTag,
					"var":         optVar,
				},
			},
			"console": {Type: "passthrough"},
			"skill": {
				Type: "meta",
				Subcommands: map[string]ManifestCmd{
					"install":   {Type: "mutation"},
					"status":    {Type: "query"},
					"uninstall": {Type: "mutation"},
					"backup": {
						Type: "meta",
						Subcommands: map[string]ManifestCmd{
							"list": {Type: "query"},
						},
					},
				},
			},
			"agent-deny": {
				Type: "meta",
				Subcommands: map[string]ManifestCmd{
					"install":   {Type: "mutation"},
					"status":    {Type: "query"},
					"uninstall": {Type: "mutation"},
				},
			},
			"status": {Type: "query"},
			"show":   {Type: "query"},
			"doctor": {Type: "query"},
			// config's six real cobra children (docs, env, init, migrate, show, validate) were
			// absent from this entry's subcommands until TASK-272/TASK-258 — Type/Description
			// are filled the same way top-level entries are (fillCommandOptions/
			// fillCommandDescriptions recurse into Subcommands), so only Type is declared here.
			// init and validate are also independently reachable at the top level
			// (init.go/validate_alias.go); their canonical_name marker lives on those top-level
			// entries, not here, since this is the canonical side of both pairs.
			"config": {
				Type: "config",
				Subcommands: map[string]ManifestCmd{
					"docs":     {Type: "mutation"},
					"env":      {Type: "mutation"},
					"init":     {Type: "config"},
					"migrate":  {Type: "mutation"},
					"show":     {Type: "query"},
					"validate": {Type: "config"},
				},
			},
			"init": {Type: "config"},
			"help": {Type: "meta"},
			// completion and help are registered by cobra inside Execute(), not by an AddCommand
			// call, so a reader grepping for rootCmd.AddCommand finds 23 and this table lists 25.
			"completion": {Type: "meta"},
		},
		Runners: map[string]ManifestRunner{
			runner.RunnerDockerCompose: {
				Trigger:     "service key present in command config",
				Description: "Executes commands in Docker Compose services",
			},
			runner.RunnerKubectl: {
				Trigger:     "pod key present in command config",
				Description: "Executes commands in Kubernetes pods via kubectl exec",
			},
			runner.RunnerLocal: {
				Trigger:     "no service or pod key defined",
				Description: "Executes commands directly on the host",
			},
		},
	}
	if c.CI != nil {
		m.CIProfiles = make(map[string]config.CIProfile, len(c.CI.Profiles)+len(config.StandardCIEntrypointNames()))
		names := make(map[string]struct{}, len(c.CI.Profiles)+len(config.StandardCIEntrypointNames()))
		for name := range c.CI.Profiles {
			names[name] = struct{}{}
		}
		if c.CI.Contract == config.StandardCIContract {
			m.CIContract = c.CI.Contract
			m.CIContractRevision = config.StandardCIContractRevision
			m.CIEntrypoints = config.StandardCIEntrypointNames()
			m.CIEntrypointInfo = config.StandardCIEntrypoints()
			for name := range c.CI.Checks {
				m.CIChecks = append(m.CIChecks, name)
			}
			sort.Strings(m.CIChecks)
			for _, name := range m.CIEntrypoints {
				names[name] = struct{}{}
			}
		}
		for name := range names {
			if profile, err := c.ResolveCIProfile(name); err == nil {
				m.CIProfiles[name] = profile
			}
		}
	}
	m.Jobs = c.Jobs
	if c.Secrets != nil {
		m.SecretTargets = c.Secrets.Targets
	}
	fillStaticCommandDescriptions(m.StaticCommands)
	fillStaticCommandOptions(m.StaticCommands)
	m.GlobalFlags = globalFlagsFromRoot()
	m.Plans = buildManifestPlans(c)

	// Collect environment keys
	envKeys := make([]string, 0, len(c.Environment))
	for k := range c.Environment {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	m.EnvKeys = envKeys

	// Build dynamic commands from interaction tree
	tree := runner.NewInteractionTree(c.Interaction)
	commands := tree.List()
	m.DynamicCommands = make(map[string]ManifestDynCmd, len(commands))

	keys := make([]string, 0, len(commands))
	for k := range commands {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// TASK-333: computed once over the whole map, same as buildCommandEntries in
	// list.go, so a canonical entry's aliases list and each alias's alias_of agree
	// with what `dva ls --json` reports for the same interaction tree.
	aliasGroups := interactionAliasGroups(commands)

	for _, k := range keys {
		cmd := commands[k]
		// usage_example carries an implicit promise that running it invokes the entry it sits
		// inside. It used to be `dva <k>` unconditionally, which for a shadowed key was the one
		// form that provably ran something else — a different command with a different
		// description, in the same document, silently.
		usage, shadowedBy, unroutable := interactionUsage(c, cmd)
		dynCmd := ManifestDynCmd{
			Description:       cmd.Description,
			Command:           cmd.Command,
			Runner:            runner.DetectRunnerType(cmd),
			UsageExample:      usage,
			ShadowedByBuiltin: shadowedBy,
			Unroutable:        unroutable,
			Owner:             ownerName(cmd),
		}
		if cmd.CanonicalAddress != "" && len(cmd.Path) == 1 {
			if k == cmd.CanonicalAddress {
				if aliases := aliasGroups[k]; len(aliases) > 0 {
					dynCmd.Aliases = aliases
				}
			} else {
				dynCmd.AliasOf = cmd.CanonicalAddress
			}
		}
		if unroutable != "" {
			dynCmd.UnroutableReason = config.ConflictAdvice(k)
		}
		if cmd.Service != "" {
			dynCmd.Service = cmd.Service
			dynCmd.ComposeMethod = cmd.Compose.Method
		}
		if cmd.Pod != "" {
			dynCmd.Pod = cmd.Pod
		}
		m.DynamicCommands[k] = dynCmd
	}

	if len(c.Subprojects) > 0 {
		m.Subprojects = make(map[string]ManifestSubproject, len(c.Subprojects))
		for name, subproject := range c.Subprojects {
			subManifest := ManifestSubproject{
				Path:        subproject.Path,
				ExcludeTags: subproject.ExcludeTags,
			}

			subs, err := config.LoadSubprojects(c.FileDir(), map[string]config.SubprojectConfig{name: subproject})
			if err != nil {
				m.Subprojects[name] = subManifest
				continue
			}
			subManifest.Jobs = subs[name].Jobs
			if subs[name].Secrets != nil {
				subManifest.SecretTargets = subs[name].Secrets.Targets
			}
			subManifest.Commands = buildManifestSubprojectCommands(c, name, subs[name])
			m.Subprojects[name] = subManifest
		}
	}

	// Build health checks section
	if len(c.HealthChecks) > 0 {
		m.HealthChecks = make(map[string]ManifestHealthCheck, len(c.HealthChecks))
		for name, hc := range c.HealthChecks {
			entry := ManifestHealthCheck{
				Type:         hc.Type,
				URL:          hc.URL,
				Address:      hc.Address,
				Command:      hc.Command,
				Start:        hc.Start,
				StartHint:    hc.StartHint,
				ReadyTimeout: hc.ReadyTimeout,
			}
			// Mark, do not strip start: a consumer scripting against the
			// manifest currently cannot tell a live start from a dead one. Omitting
			// start would hide what was configured; the mark makes the dead form
			// detectable while keeping the declared command for diagnosis. Same
			// shape as TASK-137's unroutable mark (presence is the signal).
			if hc.Start != "" || hc.StartHint != "" {
				entry.StartUnreachable = true
				entry.StartUnreachableReason = unreachableHealthCheckStartReason(name, hc)
			}
			m.HealthChecks[name] = entry
		}
	}

	return m
}

// unreachableHealthCheckStartReason matches the config warning's wording so
// validate and manifest state one reason for the same config.
func unreachableHealthCheckStartReason(name string, hc config.HealthCheckConfig) string {
	var fields []string
	if hc.Start != "" {
		fields = append(fields, "start")
	}
	if hc.StartHint != "" {
		fields = append(fields, "start_hint")
	}
	return fmt.Sprintf(
		"health_checks.%s: declares %s but top-level health_checks are not run by plans; declare a native stack entry for startup and move the check under stack.<entry>.health_checks, or remove the field",
		name, strings.Join(fields, " and "))
}

// buildManifestSubprojectCommands builds the manifest entries for one subproject's
// interaction tree.
//
// parentCfg is the owner of the namespace a consumer actually types into: `dva
// <name>:<key>` is resolved against the parent's own interaction: keys before it is ever
// read as a subproject reference (config.LiteralKeyWins), so whether that colon form
// reaches this entry can only be answered by asking parentCfg, not subCfg. usage_example
// used to be `fmt.Sprintf("dva %s:%s", name, k)` unconditionally — the same defect the
// comment on the root DynamicCommands loop above already fixed for local keys via
// interactionUsage, left unfixed here because this loop predates subprojectUsage.
//
// subCfg is the second authority, and the reason both are passed: since TASK-342 the parent
// refuses to route a key the child's own validator rejects, so an entry can now be reached by
// no invocation at all. That state is asked of the child, not derived from the parent, and it
// is why this loop marks Unroutable and leaves UsageExample empty rather than emitting a form
// that exits 1 — the promise stated on UsageExample above.
func buildManifestSubprojectCommands(parentCfg *config.Config, name string, subCfg *config.Config) map[string]ManifestDynCmd {
	subTree := runner.NewInteractionTree(subCfg.Interaction)
	subCommands := subTree.List()
	commands := make(map[string]ManifestDynCmd, len(subCommands))
	for k, cmd := range subCommands {
		usage, shadowedByLiteralKey, unroutable, unroutableReason := subprojectUsage(parentCfg, subCfg, name, k, cmd)
		dynCmd := ManifestDynCmd{
			Description:          cmd.Description,
			Command:              cmd.Command,
			Runner:               runner.DetectRunnerType(cmd),
			UsageExample:         usage,
			ShadowedByLiteralKey: shadowedByLiteralKey,
			Unroutable:           unroutable,
			UnroutableReason:     unroutableReason,
			// TASK-333: a subproject-scoped listing's owner is trivially the subproject's
			// own name — subprojects don't nest (resolveSubprojectImports runs once, at the
			// top-level Load()), so every entry here is declared directly inside subCfg.
			Owner: name,
		}
		if cmd.Service != "" {
			dynCmd.Service = cmd.Service
			dynCmd.ComposeMethod = cmd.Compose.Method
		}
		commands[k] = dynCmd
	}
	return commands
}
