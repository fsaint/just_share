// Command jsd is the Just Share server.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/fsaint/justshare/internal/backup"
	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/server"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
	"github.com/spf13/cobra"
)

var dataDir string

func defaultDataDir() string {
	if d := os.Getenv("JSD_DATA"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "justshare", "data")
}

func openStore() (*store.Store, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	return store.Open(filepath.Join(dataDir, "js.db"))
}

// loadSecret reads (or creates) the ticket HMAC key at <data>/secret.
func loadSecret() ([]byte, error) {
	p := filepath.Join(dataDir, "secret")
	b, err := os.ReadFile(p)
	if err == nil && len(b) >= 32 {
		return b, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	b = make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, os.WriteFile(p, b, 0o600)
}

func main() {
	root := &cobra.Command{Use: "jsd", Short: "Just Share server", SilenceUsage: true}
	root.PersistentFlags().StringVar(&dataDir, "data", defaultDataDir(), "data directory (db, blobs, uploads)")
	root.AddCommand(serveCmd(), tokenCmd(), backupCmd())
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}

func serveCmd() *cobra.Command {
	var addr, base, contentBase, maxFile string
	var trustCF bool
	var ratePerSec float64
	c := &cobra.Command{
		Use:   "serve",
		Short: "Run the HTTP server",
		RunE: func(cmd *cobra.Command, args []string) error {
			max, err := share.ParseSize(maxFile)
			if err != nil {
				return err
			}
			st, err := openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			bl, err := blob.New(filepath.Join(dataDir, "blobs"))
			if err != nil {
				return err
			}
			secret, err := loadSecret()
			if err != nil {
				return err
			}
			h, err := server.New(server.Config{Base: strings.TrimRight(base, "/"), ContentBase: strings.TrimRight(contentBase, "/"),
				DataDir: dataDir, MaxFile: max, Secret: secret, TrustCF: trustCF,
				Limits: server.Limits{PerSec: ratePerSec}}, st, bl)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			go server.RunPurgeLoop(ctx, st, bl, time.Hour)
			srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
			go func() {
				<-ctx.Done()
				sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				srv.Shutdown(sctx)
			}()
			log.Printf("jsd listening on %s (base %s, content %s, data %s)", addr, base, contentBase, dataDir)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
	}
	c.Flags().StringVar(&addr, "addr", ":8790", "listen address")
	c.Flags().StringVar(&base, "base", "http://localhost:8790", "public main URL")
	c.Flags().StringVar(&contentBase, "content-base", "http://127.0.0.1:8790", "public content URL (different host)")
	c.Flags().StringVar(&maxFile, "max-file", "5GB", "maximum size of one file")
	c.Flags().BoolVar(&trustCF, "trust-cf", false, "trust CF-Connecting-IP from loopback (behind cloudflared on this box)")
	c.Flags().Float64Var(&ratePerSec, "rate", server.DefaultLimits.PerSec, "requests/second per client IP (burst 120); negative disables")
	return c
}

func tokenCmd() *cobra.Command {
	c := &cobra.Command{Use: "token", Short: "Manage API tokens"}
	var name, scopes string
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a token (printed once)",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			pt, tok, err := st.CreateToken(cmd.Context(), 1, name, strings.Split(scopes, ","))
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "token %d %q (%s). Store it now; it is not shown again:\n", tok.ID, tok.Name, scopes)
			fmt.Println(pt)
			return nil
		},
	}
	create.Flags().StringVar(&name, "name", "default", "token name")
	create.Flags().StringVar(&scopes, "scopes", "shares:read,shares:write,comments:write", "comma-separated scopes")
	ls := &cobra.Command{
		Use:   "ls",
		Short: "List tokens",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			toks, err := st.ListTokens(cmd.Context(), 1)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNAME\tSCOPES\tLAST USED")
			for _, t := range toks {
				used := "never"
				if t.LastUsedAt != nil {
					used = t.LastUsedAt.Local().Format(time.DateTime)
				}
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", t.ID, t.Name, strings.Join(t.Scopes, ","), used)
			}
			return tw.Flush()
		},
	}
	revoke := &cobra.Command{
		Use:   "revoke ID",
		Short: "Revoke a token",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			var id int64
			if _, err := fmt.Sscan(args[0], &id); err != nil {
				return fmt.Errorf("invalid id %q", args[0])
			}
			return st.RevokeToken(cmd.Context(), id)
		},
	}
	c.AddCommand(create, ls, revoke)
	return c
}

func backupCmd() *cobra.Command {
	var to string
	var keep int
	c := &cobra.Command{
		Use:   "backup",
		Short: "Snapshot the database and mirror blobs into --to (safe while serving)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if to == "" {
				to = os.Getenv("JS_BACKUP_DIR")
			}
			if to == "" {
				return errors.New("--to (or JS_BACKUP_DIR) is required")
			}
			st, err := openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			r, err := backup.Run(cmd.Context(), st, filepath.Join(dataDir, "blobs"), to, keep, time.Now())
			if err != nil {
				return err
			}
			fmt.Println(r)
			return nil
		},
	}
	c.Flags().StringVar(&to, "to", "", "backup directory (default $JS_BACKUP_DIR)")
	c.Flags().IntVar(&keep, "keep", 7, "database snapshots to keep")
	return c
}
