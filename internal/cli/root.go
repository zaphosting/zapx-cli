// Package cli implements the zapx command line tool.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/zaphosting/zapx-cli/internal/config"
	"github.com/zaphosting/zapx-go/zapx"
)

// Set by GoReleaser via -ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

type app struct {
	out, errOut io.Writer
	in          io.Reader

	configPath   string
	contextName  string
	endpoint     string
	output       string
	debug        bool
	yes          bool
	pollInterval time.Duration
	timeout      time.Duration

	cfg    *config.Config
	client *zapx.Client
}

// Execute runs the CLI and returns the exit code.
func Execute() int {
	a := &app{out: os.Stdout, errOut: os.Stderr, in: os.Stdin}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	root := a.rootCmd()
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintln(a.errOut, "Error:", humanError(err))
		return 1
	}
	return 0
}

// init fills the version for binaries built with `go install ...@version`.
func init() {
	if version != "dev" {
		return
	}
	if bi, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(bi.Main.Version, "v") {
		version = strings.TrimPrefix(bi.Main.Version, "v")
	}
}

func (a *app) rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "zapx",
		Short:         "Manage ZAP-Hosting ZapX services from the command line",
		Long:          "zapx manages ZAP-Hosting ZapX services (vServers, snapshots, firewall, SSH keys, orders) through the ZapX customer API.\n\nAuthenticate with `zapx login` or set ZAPX_TOKEN.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       fmt.Sprintf("%s (commit %s, built %s)", version, commit, date),
	}
	pf := root.PersistentFlags()
	pf.StringVar(&a.configPath, "config", "", "config file (default: $ZAPX_CONFIG or <user config dir>/zapx/config.toml)")
	pf.StringVar(&a.contextName, "context", "", "context to use (default: $ZAPX_CONTEXT or the active context)")
	pf.StringVar(&a.endpoint, "endpoint", "", "API base URL (default: $ZAPX_ENDPOINT, the context's endpoint or "+zapx.DefaultEndpoint+")")
	pf.StringVarP(&a.output, "output", "o", "table", "output format: table or json")
	pf.BoolVar(&a.debug, "debug", false, "log HTTP requests to stderr (never the token)")
	pf.BoolVarP(&a.yes, "yes", "y", false, "do not ask for confirmation (required for destructive commands without a terminal)")
	pf.DurationVar(&a.pollInterval, "poll-interval", 3*time.Second, "interval for waiting on operations")
	pf.DurationVar(&a.timeout, "timeout", 30*time.Minute, "maximum time to wait for operations")

	root.AddCommand(
		a.loginCmd(), a.contextCmd(), a.meCmd(), a.servicesCmd(),
		a.regionsCmd(), a.plansCmd(), a.ordersCmd(), a.vserverCmd(), a.sshKeyCmd(),
		a.completionCmd(),
	)
	return root
}

func (a *app) loadConfig() (*config.Config, error) {
	if a.cfg != nil {
		return a.cfg, nil
	}
	p := a.configPath
	if p == "" {
		var err error
		if p, err = config.DefaultPath(); err != nil {
			return nil, err
		}
	}
	cfg, err := config.Load(p)
	if err != nil {
		return nil, err
	}
	a.cfg = cfg
	return cfg, nil
}

// resolve returns token and endpoint from flags, environment and config.
func (a *app) resolve() (token, endpoint, source string, err error) {
	cfg, err := a.loadConfig()
	if err != nil {
		return "", "", "", err
	}
	name := firstNonEmpty(a.contextName, os.Getenv("ZAPX_CONTEXT"))
	if tok := os.Getenv("ZAPX_TOKEN"); tok != "" && name == "" {
		token, source = tok, "ZAPX_TOKEN"
	} else {
		if name == "" {
			name = cfg.ActiveContext
		}
		if name == "" {
			return "", "", "", errors.New("not logged in: run `zapx login` or set ZAPX_TOKEN")
		}
		c := cfg.Get(name)
		if c == nil {
			return "", "", "", fmt.Errorf("context %q not found in %s", name, cfg.Path())
		}
		token, endpoint, source = c.Token, c.Endpoint, "context "+name
	}
	endpoint = firstNonEmpty(a.endpoint, os.Getenv("ZAPX_ENDPOINT"), endpoint, zapx.DefaultEndpoint)
	return token, endpoint, source, nil
}

func (a *app) api() (*zapx.Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	token, endpoint, _, err := a.resolve()
	if err != nil {
		return nil, err
	}
	a.client = a.newClient(token, endpoint)
	return a.client, nil
}

func (a *app) newClient(token, endpoint string) *zapx.Client {
	opts := []zapx.ClientOption{
		zapx.WithToken(token), zapx.WithEndpoint(endpoint),
		zapx.WithApplication("zapx-cli", version), zapx.WithPollInterval(a.pollInterval),
	}
	if a.debug {
		opts = append(opts, zapx.WithDebugWriter(a.errOut))
	}
	return zapx.NewClient(opts...)
}

func (a *app) waitCtx(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, a.timeout)
}

func (a *app) jsonOutput() (bool, error) {
	switch strings.ToLower(a.output) {
	case "", "table":
		return false, nil
	case "json":
		return true, nil
	}
	return false, fmt.Errorf("unknown output format %q (use table or json)", a.output)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func humanError(err error) string {
	if e, ok := zapx.AsError(err); ok {
		msg := e.Error()
		if rs := e.BlockingReasons(); len(rs) > 0 {
			parts := make([]string, 0, len(rs))
			for _, r := range rs {
				parts = append(parts, r.String())
			}
			msg += "\n  blocking reasons: " + strings.Join(parts, "; ")
		} else if len(e.Details) > 0 {
			msg += "\n  details: " + string(e.Details)
		}
		return msg
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return err.Error() + " (raise --timeout to wait longer)"
	}
	return err.Error()
}

func (a *app) completionCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "completion [bash|zsh|fish|powershell]",
		Short:     "Generate a shell completion script",
		Args:      cobra.ExactValidArgs(1),
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			switch args[0] {
			case "bash":
				return root.GenBashCompletionV2(a.out, true)
			case "zsh":
				return root.GenZshCompletion(a.out)
			case "fish":
				return root.GenFishCompletion(a.out, true)
			}
			return root.GenPowerShellCompletionWithDesc(a.out)
		},
	}
}
