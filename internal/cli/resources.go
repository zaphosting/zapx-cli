package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/zaphosting/zapx-go/zapx"
)

func (a *app) vsOrderStatusCmd() *cobra.Command {
	var wait bool
	cmd := &cobra.Command{
		Use: "order-status ORDER", Short: "Show the state of an order (and the vServer it created)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			o, err := c.Orders.Get(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if wait && o.ResourceID("vserver") == "" {
				ctx, cancel := a.waitCtx(cmd.Context())
				defer cancel()
				if _, o, err = c.Orders.WaitForResource(ctx, args[0], "vserver"); err != nil {
					return err
				}
			}
			return a.render(o, func(t *tabwriter.Writer) {
				row(t, "Order:", fmt.Sprintf("%s (#%d)", o.ID, o.OrderNumber))
				row(t, "Status:", o.Status)
				row(t, "Total:", money(o.TotalCents, o.Currency))
				for _, it := range o.Items {
					row(t, "Item:", it.Description+" -> "+it.ResourceType+" "+cell(it.ResourceID))
				}
			})
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the vServer of the order exists")
	return cmd
}

func (a *app) ordersCmd() *cobra.Command {
	var limit int
	var all bool
	cmd := &cobra.Command{
		Use: "orders", Short: "List the orders of the account, newest first", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			var list []zapx.Order
			if all {
				list, err = c.Orders.ListAll(cmd.Context())
			} else {
				var p *zapx.OrderPage
				if p, err = c.Orders.List(cmd.Context(), &zapx.OrderListOptions{Limit: limit}); err == nil {
					list = p.Orders
					if p.NextCursor != nil {
						defer a.info("There are older orders, use --all to list them.")
					}
				}
			}
			if err != nil {
				return err
			}
			return a.render(list, func(t *tabwriter.Writer) {
				row(t, "ID", "NUMBER", "STATUS", "TOTAL", "CYCLE", "CREATED", "SERVICE")
				for _, o := range list {
					var items []string
					for _, it := range o.Items {
						items = append(items, strings.TrimSpace(it.ResourceType+" "+cell(it.ResourceID)))
					}
					row(t, o.ID, o.OrderNumber, o.Status, money(o.TotalCents, o.Currency), o.BillingCycleSlug, o.CreatedAt, strings.Join(items, ", "))
				}
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 25, "number of orders to list (1-100)")
	cmd.Flags().BoolVar(&all, "all", false, "list all orders")
	return cmd
}

func (a *app) snapshotCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "snapshot", Short: "Manage snapshots of a vServer", Aliases: []string{"snapshots"}}
	cmd.AddCommand(&cobra.Command{
		Use: "list SERVER", Short: "List snapshots", Aliases: []string{"ls"}, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			list, slots, err := c.Snapshots.ListWithSlots(cmd.Context(), id)
			if err != nil {
				return err
			}
			if slots != nil {
				a.info("%d of %d snapshots used", slots.Used, slots.Limit)
			}
			return a.render(list, func(t *tabwriter.Writer) {
				row(t, "NAME", "STATUS", "RAM", "CREATED", "DESCRIPTION")
				for _, s := range list {
					row(t, s.Name, s.Status, s.IncludesRAM, s.CreatedAt, s.Description)
				}
			})
		},
	})
	var desc string
	var ram bool
	create := addNoWait(&cobra.Command{
		Use: "create SERVER NAME", Short: "Create a snapshot (name: letters and digits, max 40)", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			_, op, err := c.Snapshots.Create(cmd.Context(), id, zapx.SnapshotCreateOptions{Name: args[1], Description: desc, IncludeRAM: ram})
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, "snapshot create "+args[1])
		},
	})
	create.Flags().StringVar(&desc, "description", "", "description")
	create.Flags().BoolVar(&ram, "include-ram", false, "include the RAM state")
	cmd.AddCommand(create, addNoWait(&cobra.Command{
		Use: "rollback SERVER NAME", Short: "Roll the vServer back to a snapshot (changes since then are lost)", Args: cobra.ExactArgs(2),
		Long: "Rolls the vServer back to the snapshot. All changes since then are lost. A snapshot taken without RAM leaves the vServer stopped; start it with `zapx vserver start` afterwards.",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("Roll vServer %s back to snapshot %q? All changes since then are lost.", id, args[1])); err != nil {
				return err
			}
			op, err := c.Snapshots.Rollback(cmd.Context(), id, args[1])
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, "snapshot rollback "+args[1])
		},
	}), addNoWait(&cobra.Command{
		Use: "delete SERVER NAME", Short: "Delete a snapshot", Aliases: []string{"rm"}, Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("Delete snapshot %q of vServer %s?", args[1], id)); err != nil {
				return err
			}
			op, err := c.Snapshots.Delete(cmd.Context(), id, args[1])
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, "snapshot delete "+args[1])
		},
	}))
	return cmd
}

func (a *app) firewallCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "firewall", Short: "Manage the firewall of a vServer", Aliases: []string{"fw"}}
	cmd.AddCommand(&cobra.Command{
		Use: "show SERVER", Short: "Show options and rules", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			fw, err := c.Firewall.Get(cmd.Context(), id)
			if err != nil {
				return err
			}
			return a.render(fw, func(t *tabwriter.Writer) {
				row(t, "Enabled:", fw.Options.Enable)
				row(t, "Policy in/out:", fw.Options.PolicyIn+" / "+fw.Options.PolicyOut)
				fmt.Fprintln(t)
				row(t, "POS", "DIR", "ACTION", "MACRO", "PROTO", "SOURCE", "DEST", "DPORT", "ENABLED", "COMMENT")
				for i, r := range fw.Rules {
					pos := i
					if r.Pos != nil {
						pos = *r.Pos
					}
					en := r.Enable == nil || bool(*r.Enable)
					row(t, pos, r.Type, r.Action, r.Macro, r.Proto, r.Source, r.Dest, r.Dport, en, r.Comment)
				}
			})
		},
	})
	var policyIn, policyOut string
	opts := &cobra.Command{
		Use: "options SERVER on|off", Short: "Switch the firewall on or off and set default policies", Args: cobra.ExactArgs(2),
		Example: "  zapx vserver firewall options my-vps on --policy-in DROP --policy-out ACCEPT",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			on := strings.EqualFold(args[1], "on") || args[1] == "true" || args[1] == "1"
			if !on && !strings.EqualFold(args[1], "off") && args[1] != "false" && args[1] != "0" {
				return fmt.Errorf("second argument must be on or off")
			}
			cur, err := c.Firewall.Get(cmd.Context(), id)
			if err != nil {
				return err
			}
			o := zapx.FirewallOptions{Enable: on, PolicyIn: firstNonEmpty(strings.ToUpper(policyIn), cur.Options.PolicyIn, "DROP"),
				PolicyOut: firstNonEmpty(strings.ToUpper(policyOut), cur.Options.PolicyOut, "ACCEPT"), Digest: cur.Digest}
			if err := c.Firewall.SetOptions(cmd.Context(), id, o); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Firewall of %s: enabled=%s, in=%s, out=%s\n", id, yesNo(on), o.PolicyIn, o.PolicyOut)
			return nil
		},
	}
	opts.Flags().StringVar(&policyIn, "policy-in", "", "default policy for incoming traffic: ACCEPT, DROP, REJECT")
	opts.Flags().StringVar(&policyOut, "policy-out", "", "default policy for outgoing traffic: ACCEPT, DROP, REJECT")
	cmd.AddCommand(opts, a.fwRuleCmd())
	return cmd
}

func (a *app) fwRuleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "rule", Short: "Add, change, move or delete firewall rules"}
	var r zapx.FirewallRule
	var disabled bool
	bind := func(c *cobra.Command) {
		f := c.Flags()
		f.StringVar(&r.Type, "direction", "in", "in or out")
		f.StringVar(&r.Action, "action", "ACCEPT", "ACCEPT, DROP or REJECT")
		f.StringVar(&r.Macro, "macro", "", "service macro: SSH, HTTP, HTTPS, DNS, FTP, SMTP, IMAP, POP3, MySQL, PostgreSQL, RDP, NTP")
		f.StringVar(&r.Proto, "proto", "", "protocol, e.g. tcp or udp")
		f.StringVar(&r.Source, "source", "", "source address or CIDR")
		f.StringVar(&r.Dest, "dest", "", "destination address or CIDR")
		f.StringVar(&r.Sport, "sport", "", "source port(s)")
		f.StringVar(&r.Dport, "dport", "", "destination port(s), e.g. 25565 or 8000:8100")
		f.StringVar(&r.Comment, "comment", "", "comment")
		f.BoolVar(&disabled, "disabled", false, "create the rule disabled")
	}
	prep := func() zapx.FirewallRule {
		out := r
		out.Action = strings.ToUpper(out.Action)
		out.Enable = zapx.Ptr(zapx.FlexBool(!disabled))
		return out
	}
	add := &cobra.Command{
		Use: "add SERVER", Short: "Append a rule", Args: cobra.ExactArgs(1),
		Example: "  zapx vserver firewall rule add my-vps --macro SSH --source 203.0.113.0/24\n  zapx vserver firewall rule add my-vps --proto tcp --dport 25565 --comment minecraft",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			if err := c.Firewall.AddRule(cmd.Context(), id, prep()); err != nil {
				return err
			}
			fmt.Fprintln(a.out, "Rule added.")
			return nil
		},
	}
	bind(add)
	update := &cobra.Command{
		Use: "update SERVER POS", Short: "Replace the rule at a position (see `firewall show`)", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			pos, err := strconv.Atoi(args[1])
			if err != nil {
				return fmt.Errorf("POS must be a number")
			}
			if err := c.Firewall.UpdateRule(cmd.Context(), id, pos, prep()); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Rule %d updated.\n", pos)
			return nil
		},
	}
	bind(update)
	cmd.AddCommand(add, update, &cobra.Command{
		Use: "delete SERVER POS", Short: "Delete the rule at a position", Aliases: []string{"rm"}, Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			pos, err := strconv.Atoi(args[1])
			if err != nil {
				return fmt.Errorf("POS must be a number")
			}
			if err := a.confirm(fmt.Sprintf("Delete firewall rule %d of %s?", pos, id)); err != nil {
				return err
			}
			if err := c.Firewall.DeleteRule(cmd.Context(), id, pos); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Rule %d deleted.\n", pos)
			return nil
		},
	}, &cobra.Command{
		Use: "move SERVER POS NEWPOS", Short: "Move a rule to another position", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			pos, err1 := strconv.Atoi(args[1])
			np, err2 := strconv.Atoi(args[2])
			if err1 != nil || err2 != nil {
				return fmt.Errorf("POS and NEWPOS must be numbers")
			}
			if err := c.Firewall.MoveRule(cmd.Context(), id, pos, np); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Rule %d moved to %d.\n", pos, np)
			return nil
		},
	})
	return cmd
}

// sshKeyStatus says whether an assigned key is on the vServer.
func sshKeyStatus(k zapx.SSHKeyAssignment) string {
	switch k.DeployState {
	case "":
		return "assigned" // assigned before ZapX tracked the state
	case zapx.SSHKeyApplied:
		return "installed"
	case zapx.SSHKeyFailed:
		if k.DeployErrorKind != "" {
			return "failed (" + k.DeployErrorKind + ")"
		}
	}
	return string(k.DeployState)
}

func (a *app) vsSSHKeyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "ssh-key", Short: "Assign account SSH keys to a vServer", Aliases: []string{"ssh-keys"}}
	cmd.AddCommand(&cobra.Command{
		Use: "list SERVER", Short: "List keys assigned to the vServer", Aliases: []string{"ls"}, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			list, err := c.SSHKeys.ListAssigned(cmd.Context(), id)
			if err != nil {
				return err
			}
			return a.render(list, func(t *tabwriter.Writer) {
				row(t, "KEY ID", "NAME", "STATUS", "FINGERPRINT")
				for _, k := range list {
					row(t, firstNonEmpty(k.SSHKeyID, k.ID), k.Name, sshKeyStatus(k), k.Fingerprint)
				}
			})
		},
	}, addNoWait(&cobra.Command{
		Use: "assign SERVER KEY-ID", Short: "Assign an account key", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			op, err := c.SSHKeys.Assign(cmd.Context(), id, args[1])
			if err != nil {
				return err
			}
			what := "assign SSH key " + args[1]
			if noWait, _ := cmd.Flags().GetBool("no-wait"); noWait {
				if op == nil {
					a.info("%s: queued (check with `zapx vserver ssh-key list %s`)", what, id)
					return nil
				}
				return a.finish(cmd, c, op, what)
			}
			ctx, cancel := a.waitCtx(cmd.Context())
			defer cancel()
			if _, err := c.Jobs.Wait(ctx, op); err != nil {
				return err
			}
			a.info("%s: waiting until the key is on the vServer ...", what)
			list, err := a.waitForSSHKeys(cmd.Context(), c, id, args[1])
			if err != nil {
				return err
			}
			if js, _ := a.jsonOutput(); js {
				return a.printJSON(list[0])
			}
			fmt.Fprintf(a.out, "%s: %s\n", what, sshKeyStatus(list[0]))
			return nil
		},
	}), addNoWait(&cobra.Command{
		Use: "unassign SERVER KEY-ID", Short: "Remove a key from the vServer", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := a.vserverArgs(cmd, args)
			if err != nil {
				return err
			}
			op, err := c.SSHKeys.Unassign(cmd.Context(), id, args[1])
			if err != nil {
				return err
			}
			return a.finish(cmd, c, op, "unassign SSH key "+args[1])
		},
	}))
	return cmd
}

func (a *app) sshKeyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "ssh-key", Short: "Manage SSH keys of the account", Aliases: []string{"ssh-keys", "sshkey"}}
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List SSH keys", Aliases: []string{"ls"}, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			list, err := c.SSHKeys.List(cmd.Context())
			if err != nil {
				return err
			}
			return a.render(list, func(t *tabwriter.Writer) {
				row(t, "ID", "NAME", "TYPE", "FINGERPRINT", "DEFAULT")
				for _, k := range list {
					row(t, k.ID, k.Name, k.KeyType, k.Fingerprint, k.IsDefault)
				}
			})
		},
	})
	var pubFile, pub string
	create := &cobra.Command{
		Use: "create NAME", Short: "Upload a public key", Args: cobra.ExactArgs(1),
		Example: "  zapx ssh-key create laptop --public-key-file ~/.ssh/id_ed25519.pub",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			key := pub
			if pubFile != "" {
				b, err := os.ReadFile(expandHome(pubFile))
				if err != nil {
					return err
				}
				key = strings.TrimSpace(string(b))
			}
			if key == "" {
				return fmt.Errorf("pass --public-key-file or --public-key")
			}
			if strings.Contains(key, "PRIVATE KEY") {
				return fmt.Errorf("this is a private key; upload the .pub file")
			}
			k, err := c.SSHKeys.Create(cmd.Context(), args[0], key)
			if err != nil {
				return err
			}
			return a.render(k, func(t *tabwriter.Writer) {
				row(t, "ID:", k.ID)
				row(t, "Name:", k.Name)
				row(t, "Fingerprint:", k.Fingerprint)
			})
		},
	}
	create.Flags().StringVar(&pubFile, "public-key-file", "", "path to the public key file")
	create.Flags().StringVar(&pub, "public-key", "", "public key text")
	cmd.AddCommand(create, &cobra.Command{
		Use: "delete ID", Short: "Delete an SSH key from the account", Aliases: []string{"rm"}, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			if err := a.confirm(fmt.Sprintf("Delete SSH key %s from the account?", args[0])); err != nil {
				return err
			}
			if err := c.SSHKeys.Delete(cmd.Context(), args[0]); err != nil {
				return err
			}
			fmt.Fprintln(a.out, "SSH key deleted.")
			return nil
		},
	})
	return cmd
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return h + p[1:]
		}
	}
	return p
}
