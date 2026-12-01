package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func (a *app) collabCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "collab SLUG|URL on|off",
		Short: "Let anyone with the link edit and comment on a Markdown share, or stop it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[1] != "on" && args[1] != "off" {
				return fmt.Errorf("say on or off, not %q", args[1])
			}
			client, err := a.client(true)
			if err != nil {
				return err
			}
			m, err := client.SetCollab(cmd.Context(), args[0], args[1] == "on")
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(m)
			}
			fmt.Fprintf(a.out, "%s: collab %s\n", m.URL, args[1])
			return nil
		},
	}
}

func (a *app) pullCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pull SLUG|URL FILE",
		Short: "Write a share's current text to FILE, so your copy has the edits made from the link",
		Long: "Write the current text of one of your shares to FILE (- for stdout), replacing it.\n" +
			"After a pull, `js FILE --update SLUG` publishes your copy as the next version.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			b, m, err := client.Pull(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if args[1] == "-" {
				_, err = a.out.Write(b)
				return err
			}
			if err := os.WriteFile(args[1], b, 0o644); err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(m)
			}
			fmt.Fprintf(a.out, "%s: v%d of %s\n", args[1], m.Version, m.URL)
			return nil
		},
	}
}

func (a *app) acceptCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "accept SLUG|URL",
		Short: "Take the edits made so far: the Changes view compares from the current text",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			m, err := client.Accept(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(m)
			}
			fmt.Fprintf(a.out, "%s: changes up to v%d accepted\n", m.URL, m.Version)
			return nil
		},
	}
}

func (a *app) commentCmd() *cobra.Command {
	c := &cobra.Command{Use: "comment", Short: "List or remove comments on a collaborative share"}
	c.AddCommand(&cobra.Command{
		Use:   "ls SLUG|URL",
		Short: "List comments (no token needed)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, _ := a.client(false)
			list, err := client.Comments(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(list)
			}
			tw := tabwriter.NewWriter(a.out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tREPLY TO\tSTATE\tAUTHOR\tCOMMENT")
			for _, cm := range list {
				parent, state := "", "open"
				if cm.ParentID != nil {
					parent, state = strconv.FormatInt(*cm.ParentID, 10), ""
				} else if cm.ResolvedAt != nil {
					state = "resolved"
				}
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", cm.ID, parent, state, cm.Author, strings.Join(strings.Fields(cm.Body), " "))
			}
			return tw.Flush()
		},
	}, &cobra.Command{
		Use:   "rm SLUG|URL ID",
		Short: "Remove a comment and its replies",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[1], 10, 64)
			if err != nil {
				return fmt.Errorf("comment id must be a number, not %q", args[1])
			}
			client, err := a.client(true)
			if err != nil {
				return err
			}
			if err := client.DeleteComment(cmd.Context(), args[0], id); err != nil {
				return err
			}
			if !a.jsonOut {
				fmt.Fprintf(a.out, "removed comment %d\n", id)
			}
			return nil
		},
	})
	return c
}
