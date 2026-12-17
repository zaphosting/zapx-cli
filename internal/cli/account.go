package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/zaphosting/zapx-cli/internal/config"
	"github.com/zaphosting/zapx-go/zapx"
	"golang.org/x/term"
)

func (a *app) loginCmd() *cobra.Command {
	var name string
	var tokenStdin bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Store an API token in a named context",
		Long: "Stores an API token (create one in the ZapX dashboard under Settings → API Access) in the config file and makes the context active.\n" +
			"The token is checked with GET /api/v1/me before it is saved. The file is only readable by you (mode 0600).",
		Example: "  zapx login\n  zapx login --name work\n  echo \"$TOKEN\" | zapx login --token-stdin",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			token, err := a.readToken(tokenStdin)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(token, "zapx_") {
				return errors.New("this does not look like a ZapX API token (expected prefix zapx_)")
			}
			endpoint := firstNonEmpty(a.endpoint, os.Getenv("ZAPX_ENDPOINT"), zapx.DefaultEndpoint)
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			me, err := a.newClient(token, endpoint).Account.Me(ctx)
			if err != nil {
				return fmt.Errorf("token check failed: %w", err)
			}
			if name == "" {
				name = "default"
			}
			ctxCfg := config.Context{Name: name, Token: token}
			if endpoint != zapx.DefaultEndpoint {
				ctxCfg.Endpoint = endpoint
			}
			cfg.Upsert(ctxCfg)
			cfg.ActiveContext = name
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Logged in with token %q (context %q, %s). Saved to %s.\n", me.Token.Name, name, endpoint, cfg.Path())
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "context name (default \"default\")")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read the token from stdin instead of prompting")
	return cmd
}

func (a *app) readToken(fromStdin bool) (string, error) {
	if fromStdin {
		b, err := io.ReadAll(io.LimitReader(a.in, 4096))
		return strings.TrimSpace(string(b)), err
	}
	f, ok := a.in.(*os.File)
	if ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(a.errOut, "API token: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(a.errOut)
		return strings.TrimSpace(string(b)), err
	}
	line, err := bufio.NewReader(a.in).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (a *app) contextCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "context", Short: "Manage stored contexts", Aliases: []string{"ctx"}}
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List contexts", Aliases: []string{"ls"}, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			type item struct {
				Name     string `json:"name"`
				Endpoint string `json:"endpoint"`
				Active   bool   `json:"active"`
			}
			items := []item{}
			for _, c := range cfg.Contexts {
				items = append(items, item{c.Name, firstNonEmpty(c.Endpoint, zapx.DefaultEndpoint), c.Name == cfg.ActiveContext})
			}
			return a.render(items, func(t *tabwriter.Writer) {
				row(t, "ACTIVE", "NAME", "ENDPOINT")
				for _, i := range items {
					mark := ""
					if i.Active {
						mark = "*"
					}
					row(t, firstNonEmpty(mark, " "), i.Name, i.Endpoint)
				}
			})
		},
	}, &cobra.Command{
		Use: "use NAME", Short: "Make a context active", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			if cfg.Get(args[0]) == nil {
				return fmt.Errorf("context %q not found", args[0])
			}
			cfg.ActiveContext = args[0]
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Active context: %s\n", args[0])
			return nil
		},
	}, &cobra.Command{
		Use: "delete NAME", Short: "Delete a context (the token stays valid in ZapX)", Aliases: []string{"rm"}, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			if !cfg.Delete(args[0]) {
				return fmt.Errorf("context %q not found", args[0])
			}
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Context %s deleted. Revoke the token in the dashboard if it is no longer needed.\n", args[0])
			return nil
		},
	}, &cobra.Command{
		Use: "active", Short: "Show the active context", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, endpoint, source, err := a.resolve()
			if err != nil {
				return err
			}
			fmt.Fprintf(a.out, "%s (%s)\n", source, endpoint)
			return nil
		},
	})
	return cmd
}

func (a *app) meCmd() *cobra.Command {
	return &cobra.Command{
		Use: "me", Short: "Show the current token and its permissions", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			me, err := c.Account.Me(cmd.Context())
			if err != nil {
				return err
			}
			return a.render(me, func(t *tabwriter.Writer) {
				row(t, "User ID:", me.UserID)
				row(t, "Token:", me.Token.Name+" ("+me.Token.ID+")")
				if me.Token.ExpiresAt != nil {
					row(t, "Expires:", *me.Token.ExpiresAt)
				}
				row(t, "Account permissions:", strings.Join(me.Token.AccountPermissions, ", "))
				for _, g := range me.Token.TypeGrants {
					row(t, "All "+g.ServiceType+":", strings.Join(g.Permissions, ", "))
				}
				for _, g := range me.Token.ServiceGrants {
					row(t, g.ServiceType+" "+g.ServiceID+":", strings.Join(g.Permissions, ", "))
				}
			})
		},
	}
}

func (a *app) servicesCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "services", Short: "List all services of the account"}
	var typ string
	list := &cobra.Command{
		Use: "list", Short: "List all services the token can see", Aliases: []string{"ls"}, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			svcs, err := c.Account.Services(cmd.Context(), typ)
			if err != nil {
				return err
			}
			return a.render(svcs, func(t *tabwriter.Writer) {
				row(t, "ID", "TYPE", "NAME", "STATUS", "NUMBER")
				for _, s := range svcs {
					row(t, s.ID, s.Type, s.Name, s.Status, s.Summary["numericId"])
				}
			})
		},
	}
	list.Flags().StringVar(&typ, "type", "", "only this type (vserver, gameserver, teamspeak, dedicated, discord_bot, domain)")
	cmd.AddCommand(list)
	return cmd
}

func (a *app) regionsCmd() *cobra.Command {
	var product string
	cmd := &cobra.Command{
		Use: "regions", Short: "List regions a product can be ordered in", Args: cobra.NoArgs,
		Example: "  zapx regions\n  zapx regions --product gameserver\n  zapx regions --all",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			if all, _ := cmd.Flags().GetBool("all"); all {
				product = ""
			}
			regions, err := c.Catalog.Regions(cmd.Context(), product)
			if err != nil {
				return err
			}
			return a.render(regions, func(t *tabwriter.Writer) {
				row(t, "SLUG", "NAME", "COUNTRY")
				for _, r := range regions {
					row(t, r.RegionSlug, firstNonEmpty(r.DisplayName, r.Name), r.Country)
				}
			})
		},
	}
	cmd.Flags().StringVar(&product, "product", zapx.ProductVServer, "product slug (see `zapx plans --products`)")
	cmd.Flags().Bool("all", false, "all active regions, not only the ones of a product")
	return cmd
}

func (a *app) plansCmd() *cobra.Command {
	var product, game string
	var products bool
	cmd := &cobra.Command{
		Use: "plans", Short: "List plans and prices of a product", Args: cobra.NoArgs,
		Example: "  zapx plans                 # vServer plans\n  zapx plans --products      # all product slugs\n  zapx plans --product gameserver --game minecraft",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			if products {
				ps, err := c.Catalog.Products(cmd.Context())
				if err != nil {
					return err
				}
				return a.render(ps, func(t *tabwriter.Writer) {
					row(t, "SLUG", "NAME", "KIND", "REGIONS", "CUSTOM CONFIG")
					for _, p := range ps {
						row(t, p.ProductSlug, p.Name, p.ProductKind, p.SupportsRegionSelection, p.AllowCustomConfig)
					}
				})
			}
			cat, err := c.Catalog.Plans(cmd.Context(), product, game)
			if err != nil {
				return err
			}
			return a.render(cat, func(t *tabwriter.Writer) {
				row(t, "SLUG", "NAME", "CPU", "RAM", "DISK", "PRICE", "BILLING CYCLES")
				for _, p := range cat.Plans {
					cycles := make([]string, 0, len(p.BillingCycles))
					for _, bc := range p.BillingCycles {
						cycles = append(cycles, fmt.Sprintf("%s (%dd)", bc.Slug, bc.IntervalCount))
					}
					ram := "-"
					if p.Resources.RAMMB != nil {
						ram = fmt.Sprintf("%d GB", *p.Resources.RAMMB/1024)
					}
					disk := "-"
					if p.Resources.DiskGB != nil {
						disk = fmt.Sprintf("%d GB", *p.Resources.DiskGB)
					}
					row(t, p.PlanSlug, p.Name, p.Resources.CPUCores, ram, disk, money(p.AmountCents, p.Currency), strings.Join(cycles, ", "))
				}
			})
		},
	}
	cmd.Flags().StringVar(&product, "product", zapx.ProductVServer, "product slug")
	cmd.Flags().StringVar(&game, "game", "", "game slug (gameserver prices depend on the game)")
	cmd.Flags().BoolVar(&products, "products", false, "list the product slugs instead")
	return cmd
}
