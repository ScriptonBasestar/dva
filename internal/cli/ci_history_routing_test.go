package cli

import (
	"context"
	"reflect"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/spf13/cobra"
)

func TestCIHistoryRoutesBuiltinsAndExplicitProfiles(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		args                            []string
		wantParent, wantStatus, wantErr bool
		wantFresh, wantLookup, wantDry  bool
	}{
		{name: "bare history", args: []string{"history"}, wantStatus: true},
		{name: "fresh after profile", args: []string{"run", "history", "--fresh"}, wantParent: true, wantFresh: true},
		{name: "fresh before profile", args: []string{"--fresh", "run", "history"}, wantParent: true, wantFresh: true},
		{name: "lookup", args: []string{"run", "history", "--lookup"}, wantParent: true, wantLookup: true},
		{name: "dry run", args: []string{"run", "history", "--dry-run"}, wantParent: true, wantDry: true},
		{name: "reject execution flags", args: []string{"history", "--fresh"}, wantErr: true},
		{name: "run requires profile", args: []string{"run"}, wantErr: true},
		{name: "root only", args: []string{"history", "--root", "/tmp"}, wantStatus: true},
		{name: "profile only", args: []string{"history", "--profile", "full"}, wantStatus: true},
		{name: "empty root", args: []string{"history", "--root=", "--profile", "full"}, wantErr: true},
		{name: "empty profile", args: []string{"history", "--root", "/tmp", "--profile= "}, wantErr: true},
		{name: "explicit analysis", args: []string{"history", "--root", "/tmp", "--profile", "full"}, wantStatus: true},
		{name: "repository analysis", args: []string{"history", "--repository-local-id", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "--profile", "full"}, wantStatus: true},
		{name: "repository default profile", args: []string{"history", "--repository-local-id", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, wantStatus: true},
		{name: "invalid repository", args: []string{"history", "--repository-local-id", "bad", "--profile", "full"}, wantErr: true},
		{name: "conflicting selectors", args: []string{"history", "--root", "/tmp", "--repository-local-id", "current", "--profile", "full"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type contextKey struct{}
			ctx := context.WithValue(context.Background(), contextKey{}, "marker")
			var parentCalls, statusCalls int
			var gotArgs []string
			var fresh, lookup, dry bool
			parent := &cobra.Command{Use: "ci [profile]", SilenceErrors: true, SilenceUsage: true,
				RunE: func(cmd *cobra.Command, args []string) error {
					parentCalls++
					gotArgs = args
					if cmd.Context().Value(contextKey{}) != "marker" {
						t.Error("lost command context")
					}
					return nil
				}}
			parent.Flags().BoolVar(&fresh, "fresh", false, "")
			parent.Flags().BoolVar(&lookup, "lookup", false, "")
			parent.PersistentFlags().BoolVar(&dry, "dry-run", false, "")
			parent.AddCommand(newCIRunCommand(parent), newCIHistoryCommand(func(string) ([]cirun.Report, error) {
				statusCalls++
				return nil, nil
			}))
			parent.SetArgs(tc.args)
			err := parent.ExecuteContext(ctx)
			if (err != nil) != tc.wantErr || (parentCalls == 1) != tc.wantParent || (statusCalls == 1) != tc.wantStatus {
				t.Fatalf("err=%v parent=%d status=%d", err, parentCalls, statusCalls)
			}
			if tc.wantParent && !reflect.DeepEqual(gotArgs, []string{"history"}) {
				t.Fatalf("args=%v", gotArgs)
			}
			if fresh != tc.wantFresh || lookup != tc.wantLookup || dry != tc.wantDry {
				t.Fatalf("flags fresh=%v lookup=%v dry=%v", fresh, lookup, dry)
			}
		})
	}
}

func TestCIBareShowsHelpBeforeSupervisor(t *testing.T) {
	t.Setenv(ciSupervisorEnv, "invalid-for-execution")
	cmd := &cobra.Command{Use: "ci", RunE: ciCmd.RunE}
	help := false
	cmd.SetHelpFunc(func(*cobra.Command, []string) { help = true })
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil || !help {
		t.Fatalf("bare ci: help=%v err=%v", help, err)
	}
	if err := cmd.RunE(cmd, []string{" "}); err == nil {
		t.Fatal("blank profile accepted")
	}
}
