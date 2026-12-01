// Package cli implements the `js` command.
package cli

import (
	"encoding/json"
	"io"

	"github.com/fsaint/justshare/internal/api"
	"github.com/spf13/cobra"
)

type app struct {
	stdin       io.Reader
	out, errOut io.Writer
	server      string
	jsonOut     bool
}

func (a *app) client(needToken bool) (*api.Client, error) {
	srv := resolveServer(a.server)
	tok := resolveToken(srv)
	if needToken && tok == "" {
		return nil, errNoToken
	}
	return api.NewClient(srv, tok), nil
}

func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.out)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// NewRoot builds the `js` command tree. `js <path>` is shorthand for `js put <path>`.
func NewRoot(stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	a := &app{stdin: stdin, out: stdout, errOut: stderr}
	root := &cobra.Command{
		Use:           "js [path|-]",
		Short:         "Just Share: turn a file, stdin or the clipboard into a link",
		SilenceUsage:  true,
		SilenceErrors: false,
		Args:          cobra.ArbitraryArgs,
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().StringVar(&a.server, "server", "", "server URL (default $JS_SERVER, config, or "+DefaultServer+")")
	root.PersistentFlags().BoolVar(&a.jsonOut, "json", false, "JSON output")
	po := &putOpts{}
	addPutFlags(root, po)
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 && !po.clip {
			return cmd.Help()
		}
		return a.put(cmd, args, po)
	}
	root.AddCommand(a.putCmd(), a.lsCmd(), a.infoCmd(), a.readCmd(), a.openCmd(), a.tokenCmd(),
		a.lifecycleCmd("expire", "Expire a share now"), a.lifecycleCmd("revive", "Clear a share's expiry (within the 7-day grace)"),
		a.rmCmd(), a.collabCmd(), a.pullCmd(), a.acceptCmd(), a.commentCmd())
	return root
}
