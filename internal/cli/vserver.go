package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/zaphosting/zapx-go/zapx"
)

var idPattern = regexp.MustCompile(`^c[a-z0-9]{20,}$`)

// resolveVServer accepts an id, the dashboard number or the exact name.
func (a *app) resolveVServer(ctx context.Context, c *zapx.Client, ref string) (string, error) {
	if idPattern.MatchString(ref) {
		return ref, nil
	}
	v, err := c.VServers.GetByIDOrName(ctx, ref)
	if err != nil {
		return "", err
	}
	return v.ID, nil
}

func (a *app) vserverArgs(cmd *cobra.Command, args []string) (*zapx.Client, string, error) {
	c, err := a.api()
	if err != nil {
		return nil, "", err
	}
	id, err := a.resolveVServer(cmd.Context(), c, args[0])
	return c, id, err
}

// finish waits for an operation unless --no-wait is set.
func (a *app) finish(cmd *cobra.Command, c *zapx.Client, op *zapx.Operation, what string) error {
	noWait, _ := cmd.Flags().GetBool("no-wait")
	if op == nil {
		a.info("%s: done", what)
		return nil
	}
	if noWait {
		if js, _ := a.jsonOutput(); js {
			return a.printJSON(op)
		}
		fmt.Fprintf(a.out, "%s: operation %s %s (check with `zapx vserver operation %s`)\n", what, op.ID, op.Status, op.ID)
		return nil
	}
	a.info("%s: waiting for operation %s ...", what, op.ID)
	ctx, cancel := a.waitCtx(cmd.Context())
	defer cancel()
	done, err := c.Jobs.Wait(ctx, op)
	if err != nil {
		return err
	}
	if js, _ := a.jsonOutput(); js {
		return a.printJSON(done)
	}
	fmt.Fprintf(a.out, "%s: %s\n", what, done.Status)
	return nil
}

// sshKeyWait limits how long the CLI waits for SSH keys to reach the vServer
// (normally a few seconds). A shorter --timeout wins.
const sshKeyWait = 5 * time.Minute

// waitForSSHKeys waits until assigned keys are on the vServer. A stopped
// vServer is no error: the key is assigned and installed once it runs.
func (a *app) waitForSSHKeys(ctx context.Context, c *zapx.Client, id string, keys ...string) ([]zapx.SSHKeyAssignment, error) {
	ctx, cancel := context.WithTimeout(ctx, min(a.timeout, sshKeyWait))
	defer cancel()
	list, err := c.SSHKeys.WaitUntilApplied(ctx, id, keys...)
	var de *zapx.SSHKeyDeployError
	switch {
	case errors.As(err, &de):
		return list, fmt.Errorf("%w: make sure the vServer is running, then run `zapx vserver ssh-key assign %s %s` again", err, id, de.Assignment.SSHKeyID)
	case errors.Is(err, zapx.ErrSSHKeyServerStopped):
		a.info("The vServer is stopped: the SSH key is assigned but not installed yet. Start the vServer and check with `zapx vserver ssh-key list %s`; if the status is failed, assign the key again.", id)
		return list, nil
	case errors.Is(err, context.DeadlineExceeded):
		return list, fmt.Errorf("the SSH key is assigned but not installed yet; check with `zapx vserver ssh-key list %s`: %w", id, err)
	}
	return list, err
}

func addNoWait(cmd *cobra.Command) *cobra.Command {
	cmd.Flags().Bool("no-wait", false, "return after the operation was queued")
	return cmd
}

func (a *app) vserverCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "vserver", Short: "Manage vServers", Aliases: []string{"vservers", "vps"}}
	cmd.AddCommand(
		a.vsListCmd(), a.vsShowCmd(),
		a.vsPowerCmd("start", "Start a vServer", func(ctx context.Context, c *zapx.Client, id string) (*zapx.Operation, error) {
			return c.VServers.Start(ctx, id)
		}),
		a.vsPowerCmd("stop", "Stop a vServer (hard stop)", func(ctx context.Context, c *zapx.Client, id string) (*zapx.Operation, error) {
			return c.VServers.Stop(ctx, id)
		}),
		a.vsPowerCmd("restart", "Restart a vServer", func(ctx context.Context, c *zapx.Client, id string) (*zapx.Operation, error) {
			return c.VServers.Restart(ctx, id)
		}),
		a.vsReinstallCmd(), a.vsRescueCmd(), a.vsRenameCmd(), a.vsTemplatesCmd(),
		a.vsOrderCmd(), a.vsBillingCmd(), a.vsCancelCmd(), a.vsRevokeCancelCmd(),
		a.vsOperationCmd(), a.vsOrderStatusCmd(), a.snapshotCmd(), a.firewallCmd(), a.vsSSHKeyCmd(),
	)
	return cmd
}

func (a *app) vsListCmd() *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List vServers", Aliases: []string{"ls"}, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			list, err := c.VServers.List(cmd.Context())
			if err != nil {
				return err
			}
			return a.render(list, func(t *tabwriter.Writer) {
				row(t, "ID", "NUMBER", "NAME", "STATUS", "IPV4", "OS", "REGION")
				for _, v := range list {
					row(t, v.ID, v.NumericID, v.Name, v.Status, v.PrimaryIP, v.Template, firstNonEmpty(cell(v.RegionDisplayName), cell(v.Region)))
				}
			})
		},
	}
}

func withSlug(name string, slug *string) string {
	if slug == nil || *slug == "" || *slug == name {
		return name
	}
	return name + " (" + *slug + ")"
}

func (a *app) vsShowCmd() *cobra.Command {
	return &cobra.Command{
		Use: "show SERVER", Short: "Show a vServer (id, number or name)", Aliases: []string{"get", "describe"}, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			v, err := c.VServers.Get(cmd.Context(), id)
			if err != nil {
				return err
			}
			cfg, cerr := c.VServers.Config(cmd.Context(), id)
			if js, _ := a.jsonOutput(); js {
				return a.printJSON(struct {
					*zapx.VServer
					Config *zapx.VServerConfig `json:"config,omitempty"`
				}{v, cfg})
			}
			return a.render(v, func(t *tabwriter.Writer) {
				row(t, "ID:", v.ID)
				row(t, "Number:", v.NumericID)
				row(t, "Name:", v.Name)
				row(t, "Status:", v.Status)
				row(t, "Plan:", v.PlanSlug)
				row(t, "Billing cycle:", v.BillingCycleSlug)
				row(t, "OS:", v.Template)
				row(t, "Template:", v.TemplateID)
				row(t, "Region:", withSlug(firstNonEmpty(cell(v.RegionDisplayName), cell(v.Region)), v.RegionSlug))
				row(t, "IPv4:", v.PrimaryIP)
				row(t, "IPv6:", v.IPv6Address)
				row(t, "IPv6 prefix:", v.IPv6Prefix)
				if cerr == nil {
					row(t, "Hostname:", cfg.Hostname)
					row(t, "CPU cores:", cfg.Resources.Cores)
					row(t, "RAM (MB):", cfg.Resources.MemoryMB)
					row(t, "Disk (GB):", cfg.Resources.DiskGB)
					row(t, "Rescue mode:", cfg.Features.RescueEnabled)
				}
				row(t, "Access:", v.Source)
				row(t, "Created:", v.CreatedAt)
			})
		},
	}
}

func (a *app) vsPowerCmd(name, short string, fn func(context.Context, *zapx.Client, string) (*zapx.Operation, error)) *cobra.Command {
	return addNoWait(&cobra.Command{
		Use: name + " SERVER", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			op, err := fn(cmd.Context(), c, id)
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, name+" "+id)
		},
	})
}

func (a *app) vsReinstallCmd() *cobra.Command {
	var template string
	var resetFirewall bool
	cmd := addNoWait(&cobra.Command{
		Use: "reinstall SERVER", Short: "Reinstall the OS (deletes all data and snapshots of the server)", Args: cobra.ExactArgs(1),
		Example: "  zapx vserver templates\n  zapx vserver reinstall my-vps --template <template-id> --yes",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			q := fmt.Sprintf("Reinstall vServer %s? All data on its disk and all its snapshots are lost.", id)
			if resetFirewall {
				q += " The firewall is reset: all its rules are removed and all traffic is allowed."
			} else {
				q += " The firewall rules are kept."
			}
			if err := a.confirm(q); err != nil {
				return err
			}
			op, err := c.VServers.Reinstall(cmd.Context(), id, zapx.ReinstallOptions{TemplateID: template, ResetFirewall: resetFirewall})
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, "reinstall "+id)
		},
	})
	cmd.Flags().StringVar(&template, "template", "", "OS template id (see `zapx vserver templates`, default: current OS)")
	cmd.Flags().BoolVar(&resetFirewall, "reset-firewall", false, "remove all firewall rules instead of keeping them")
	return cmd
}

func (a *app) vsRescueCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "rescue", Short: "Boot into or leave the rescue system"}
	cmd.AddCommand(addNoWait(&cobra.Command{
		Use: "enable SERVER", Short: "Boot the rescue system", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("Restart vServer %s into the rescue system?", id)); err != nil {
				return err
			}
			op, err := c.VServers.EnableRescue(cmd.Context(), id)
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, "rescue enable "+id)
		},
	}), addNoWait(&cobra.Command{
		Use: "disable SERVER", Short: "Leave the rescue system", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			op, err := c.VServers.DisableRescue(cmd.Context(), id)
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, "rescue disable "+id)
		},
	}))
	return cmd
}

func (a *app) vsRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use: "rename SERVER NAME", Short: "Change the display name", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			if err := c.VServers.Rename(cmd.Context(), id, args[1]); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "vServer %s renamed to %q\n", id, args[1])
			return nil
		},
	}
}

func (a *app) vsTemplatesCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use: "templates", Short: "List OS templates for ordering and reinstalling", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			list, err := c.Catalog.VServerTemplates(cmd.Context())
			if err != nil {
				return err
			}
			if !all {
				kept := list[:0]
				for _, t := range list {
					if !t.IsEndOfLife {
						kept = append(kept, t)
					}
				}
				list = kept
			}
			return a.render(list, func(t *tabwriter.Writer) {
				row(t, "ID", "NAME", "LANGUAGE", "WINDOWS", "MIN DISK", "END OF LIFE")
				for _, x := range list {
					row(t, x.ID, x.DisplayName, x.Language, x.IsWindows, x.MinDiskGB, x.IsEndOfLife)
				}
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "include end-of-life releases")
	return cmd
}

func (a *app) vsOperationCmd() *cobra.Command {
	var wait bool
	cmd := &cobra.Command{
		Use: "operation ID", Short: "Show (or wait for) an async operation", Aliases: []string{"job"}, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			op, err := c.Jobs.Get(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if wait {
				ctx, cancel := a.waitCtx(cmd.Context())
				defer cancel()
				if op, err = c.Jobs.Wait(ctx, op); err != nil {
					return err
				}
			}
			return a.render(op, func(t *tabwriter.Writer) {
				row(t, "ID:", op.ID)
				row(t, "Status:", op.Status)
				row(t, "Action:", op.Action)
				row(t, "Service:", op.ServiceType+" "+op.ServiceID)
				row(t, "Error:", op.Error)
				row(t, "Updated:", op.UpdatedAt)
			})
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the operation finished")
	return cmd
}

func (a *app) vsBillingCmd() *cobra.Command {
	return &cobra.Command{
		Use: "billing SERVER", Short: "Show term, renewal and cancellation state", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			b, err := c.VServers.Billing(cmd.Context(), id)
			if err != nil {
				return err
			}
			return a.render(b, func(t *tabwriter.Writer) { billingTable(t, b) })
		},
	}
}

func billingTable(t *tabwriter.Writer, b *zapx.Billing) {
	row(t, "Billing model:", b.BillingModel)
	if s := b.Subscription; s != nil {
		row(t, "Subscription:", s.Status)
		row(t, "Current term:", cell(s.CurrentPeriodStart)+" - "+cell(s.CurrentPeriodEnd))
	}
	row(t, "Auto-renew:", b.AutoRenew)
	row(t, "Cancellation pending:", b.Cancellation.Pending)
	row(t, "Ends at:", b.Cancellation.EffectiveAt)
	row(t, "Notice period (days):", b.NoticePeriodDays)
	for _, k := range []string{"cancel", "revokeCancellation"} {
		if act, ok := b.Actions[k]; ok && act.Available != nil {
			v := yesNo(*act.Available)
			if !*act.Available && act.Reason != "" {
				v += " (" + act.Reason + ")"
			}
			row(t, k+" possible:", v)
		}
	}
}

func (a *app) vsCancelCmd() *cobra.Command {
	var rating int
	var feedback string
	cmd := &cobra.Command{
		Use:   "cancel SERVER",
		Short: "Cancel a vServer at the end of its term",
		Long:  "Cancels the subscription. The vServer keeps running until the end of the paid term and is deleted afterwards. A cancellation can be withdrawn with `zapx vserver revoke-cancel` until then.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("Cancel vServer %s at the end of its term?", id)); err != nil {
				return err
			}
			b, err := c.VServers.Cancel(cmd.Context(), id, &zapx.CancelOptions{Rating: rating, Feedback: feedback})
			if err != nil {
				return err
			}
			return a.render(b, func(t *tabwriter.Writer) { billingTable(t, b) })
		},
	}
	cmd.Flags().IntVar(&rating, "rating", 0, "optional rating of ZAP-Hosting (1-5)")
	cmd.Flags().StringVar(&feedback, "feedback", "", "optional reason for the cancellation")
	return cmd
}

func (a *app) vsRevokeCancelCmd() *cobra.Command {
	return &cobra.Command{
		Use: "revoke-cancel SERVER", Short: "Withdraw a pending cancellation", Aliases: []string{"revoke-cancellation"}, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			b, err := c.VServers.RevokeCancellation(cmd.Context(), id)
			if err != nil {
				return err
			}
			return a.render(b, func(t *tabwriter.Writer) { billingTable(t, b) })
		},
	}
}

func (a *app) vsOrderCmd() *cobra.Command {
	var plan, cycle, region, template, name, hostname, coupon, idemKey string
	var sshKeys []string
	var previewOnly, noWait, immediateStart bool
	cmd := &cobra.Command{
		Use:   "order",
		Short: "Order a new vServer (charges your default payment method)",
		Long: "Orders a new vServer. The price preview is always shown first; the order is only placed after confirmation (or with --yes).\n" +
			"By default the command waits until the vServer is running and prints it.",
		Example: "  zapx plans && zapx regions && zapx vserver templates\n" +
			"  zapx vserver order --plan vps-4gb --cycle monthly --region de-egh --template <template-id> --name web-1\n" +
			"  zapx vserver order --plan vps-4gb --region de-egh --template <template-id> --preview",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			if noWait && len(sshKeys) > 0 {
				return fmt.Errorf("--ssh-key does not work with --no-wait: the keys are assigned after the vServer is running")
			}
			req := zapx.VServerOrder(plan, cycle, region, template, name, hostname)
			if coupon != "" {
				req.Options = &zapx.OrderOptions{CouponCode: coupon}
			}
			pv, err := c.Orders.Preview(cmd.Context(), req)
			if err != nil {
				return err
			}
			js, _ := a.jsonOutput()
			if previewOnly {
				return a.render(pv, func(t *tabwriter.Writer) { previewTable(t, pv) })
			}
			if !js {
				tw := tabwriter.NewWriter(a.errOut, 0, 0, 2, ' ', 0)
				previewTable(tw, pv)
				tw.Flush()
			}
			if !pv.Allowed {
				reasons := make([]string, 0, len(pv.BlockingReasons))
				for _, r := range pv.BlockingReasons {
					reasons = append(reasons, r.String())
				}
				return fmt.Errorf("the order is blocked: %s", strings.Join(reasons, "; "))
			}
			if err := a.confirm(fmt.Sprintf("Order this vServer for %s? Your default payment method is charged.", money(pv.TotalCents, pv.Currency))); err != nil {
				return err
			}
			// Right of withdrawal: never declare this silently, not even with --yes.
			if !immediateStart && !a.yes {
				immediateStart = a.confirm("Most orders need this declaration: \""+zapx.ImmediateStartDeclaration+"\" Do you declare this?") == nil
			}
			req.RequestImmediateStart = immediateStart
			res, err := c.Orders.Create(cmd.Context(), req, idemKey)
			if zapx.IsErrorCode(err, zapx.ErrorCodeImmediateStartRequired) {
				return fmt.Errorf("nothing was ordered: this order needs your declaration \"%s\" Add --request-immediate-start if you agree", zapx.ImmediateStartDeclaration)
			}
			if err != nil {
				return err
			}
			a.info("Order %s placed (status %s, idempotency key %s).", res.OrderID, res.Status, res.IdempotencyKey)
			if noWait {
				return a.render(res, func(t *tabwriter.Writer) {
					row(t, "Order:", res.OrderID)
					row(t, "Status:", res.Status)
				})
			}
			ctx, cancel := a.waitCtx(cmd.Context())
			defer cancel()
			id, _, err := c.Orders.WaitForResource(ctx, res.OrderID, "vserver")
			if err != nil {
				return fmt.Errorf("%w (resume with `zapx vserver order-status %s`)", err, res.OrderID)
			}
			a.info("vServer %s created, waiting until it is running ...", id)
			v, err := c.VServers.WaitUntilReady(ctx, id)
			if err != nil {
				return err
			}
			for _, k := range sshKeys {
				op, err := c.SSHKeys.Assign(cmd.Context(), id, k)
				if err == nil {
					_, err = c.Jobs.Wait(ctx, op)
				}
				if err != nil {
					return fmt.Errorf("assign SSH key %s: %w", k, err)
				}
			}
			var keyErr error
			if len(sshKeys) > 0 {
				a.info("Installing %d SSH key(s) ...", len(sshKeys))
				_, keyErr = a.waitForSSHKeys(cmd.Context(), c, id, sshKeys...)
			}
			// The order itself succeeded: print the vServer even if a key failed.
			if err := a.render(v, func(t *tabwriter.Writer) {
				row(t, "ID:", v.ID)
				row(t, "Name:", v.Name)
				row(t, "Status:", v.Status)
				row(t, "IPv4:", v.PrimaryIP)
				row(t, "IPv6:", v.IPv6Address)
				row(t, "Order:", res.OrderID)
			}); err != nil {
				return err
			}
			return keyErr
		},
	}
	f := cmd.Flags()
	f.BoolVar(&immediateStart, "request-immediate-start", false, "declare: "+zapx.ImmediateStartDeclaration)
	f.StringVar(&plan, "plan", "", "plan slug (see `zapx plans`)")
	f.StringVar(&cycle, "cycle", zapx.BillingCycleMonthly, "billing cycle: 3-day, monthly, quarterly, semi-annual, annual")
	f.StringVar(&region, "region", "", "region slug (see `zapx regions`)")
	f.StringVar(&template, "template", "", "OS template id (see `zapx vserver templates`)")
	f.StringVar(&name, "name", "", "display name")
	f.StringVar(&hostname, "hostname", "", "hostname (letters, digits, hyphens)")
	f.StringVar(&coupon, "coupon", "", "coupon code")
	f.StringVar(&idemKey, "idempotency-key", "", "reuse a key to retry an order safely (default: random)")
	f.StringSliceVar(&sshKeys, "ssh-key", nil, "account SSH key id to assign after creation (repeatable)")
	f.BoolVar(&previewOnly, "preview", false, "only show price and blockers, do not order")
	f.BoolVar(&noWait, "no-wait", false, "return right after the order was placed")
	_ = cmd.MarkFlagRequired("plan")
	_ = cmd.MarkFlagRequired("template")
	return cmd
}

func previewTable(t *tabwriter.Writer, pv *zapx.OrderPreview) {
	for _, l := range pv.Lines {
		row(t, l.Label+":", money(l.AmountCents, pv.Currency))
	}
	if pv.DiscountCents != 0 {
		row(t, "Discount:", money(-pv.DiscountCents, pv.Currency))
	}
	if pv.TaxCents != nil {
		tax := money(*pv.TaxCents, pv.Currency)
		if pv.TaxRatePercent != nil {
			tax += fmt.Sprintf(" (%.4g %%)", *pv.TaxRatePercent)
		}
		row(t, "Tax:", tax)
	}
	row(t, "Total:", money(pv.TotalCents, pv.Currency))
	row(t, "Allowed:", pv.Allowed)
	for _, r := range pv.BlockingReasons {
		row(t, "Blocked:", r.String())
	}
}
