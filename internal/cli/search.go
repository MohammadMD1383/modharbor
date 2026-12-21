package cli

import (
	"fmt"
	"strings"

	"github.com/MohammadMD1383/modharbor/internal/provider/modrinth"
	"github.com/MohammadMD1383/modharbor/internal/ui"
	"github.com/spf13/cobra"
)

func newSearchCmd() *cobra.Command {
	var (
		limit    int
		page     int
		sortBy   string
		category string
	)

	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search Modrinth",
		Long: strings.TrimSpace(`
Search the Modrinth catalogue.

Filters for the current instance's Minecraft version and loader are applied by
default when an instance is in scope, so results are installable as-is.
`),
		Example: examples(`
  modharbor search performance
  modharbor search hud --instance 26.3-fabric-mod
  modharbor search shaders --loader fabric --sort downloads
  modharbor search health bars --page 2
  modharbor search health bars --limit 50
`),
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := bootstrap()
			if err != nil {
				return fail("%v", err)
			}

			if limit < 1 || limit > 100 {
				return fail("--limit must be between 1 and 100 (Modrinth's page size limit)")
			}
			if page < 1 {
				return fail("--page must be 1 or more")
			}
			opts := modrinth.SearchOptions{Limit: limit, Offset: (page - 1) * limit}
			if flagLoader != "" {
				opts.Loader = flagLoader
			}
			if category != "" {
				opts.Categories = []string{category}
			}
			switch sortBy {
			case "downloads", "download":
				opts.Index = "downloads"
			case "follows", "popularity":
				opts.Index = "follows"
			case "newest":
				opts.Index = "newest"
			case "updated":
				opts.Index = "updated"
			case "", "relevance":
				// API default.
			default:
				return fail("unknown sort %q; use relevance, downloads, follows or newest", sortBy)
			}

			// When an instance is in scope, filter results to versions that
			// are actually installable there. Failing to resolve one is fine:
			// search should still work without a Minecraft directory, so this
			// goes through the same resolution path as every other command and
			// discards the error rather than reporting a message it will not act on.
			var mcVersion string
			if inst, err := resolveInstance(a, nil); err == nil {
				mcVersion = inst.MCVersion
				if opts.Loader == "" {
					opts.Loader = loaderName(inst.Type)
				}
			}
			opts.GameVersion = mcVersion

			res, err := a.MR().Search(cmd.Context(), strings.Join(args, " "), opts)
			if err != nil {
				return fail("%v", err)
			}
			if flagJSON {
				return printJSON(res)
			}
			if len(res.Hits) == 0 {
				if page > 1 && res.TotalHits > 0 {
					ui.Warn("page %d is past the last result (%d in total)", page, res.TotalHits)
					ui.Blank()
					return nil
				}
				ui.Warn("no results")
				ui.Blank()
				return nil
			}

			subtitle := strings.Join(args, " ")
			if mcVersion != "" {
				subtitle += "  ·  MC " + mcVersion
			}
			ui.Heading("Modrinth search", subtitle)
			ui.Blank()

			// No slug column: rendering only its first letter was a leftover,
			// and produced a column of meaningless single characters. The title
			// identifies a project well enough, and `modharbor info` prints the
			// slug when it is actually needed.
			// The slug is shown in full because it is what `add` and
			// `info` take; the hint below tells the user to use it.
			tab := ui.NewTable("PROJECT", "SLUG", "DESCRIPTION", "DL", "★")
			tab.Align(3, ui.AlignRight)
			tab.Align(4, ui.AlignRight)

			for _, h := range res.Hits {
				tab.Row(
					ui.Truncate(h.Title, 24),
					h.Slug,
					ui.Muted(ui.Truncate(h.Description, 44)),
					compactCount(h.Downloads),
					compactCount(h.Follows),
				)
			}
			// The footer used to print only the total ("39 results") under a
			// page of 20, which read as if the other 19 had been lost.
			first := opts.Offset + 1
			last := opts.Offset + len(res.Hits)
			footer := fmt.Sprintf("%d results", res.TotalHits)
			if first > 1 || last < res.TotalHits {
				footer = fmt.Sprintf("%d–%d of %d results", first, last, res.TotalHits)
			}
			tab.Footer(footer, "", "", "", "")
			tab.Render()
			if last < res.TotalHits {
				ui.Hint("more: `modharbor search %s --page %d`, or raise --limit (max 100)",
					strings.Join(args, " "), page+1)
			}
			ui.Hint("install with `modharbor add <slug>`")
			ui.Blank()
			return nil
		},
	}

	f := cmd.Flags()
	f.IntVarP(&limit, "limit", "n", 20, "results per page (1-100)")
	f.IntVarP(&page, "page", "p", 1, "page of results to show")
	f.StringVarP(&sortBy, "sort", "s", "relevance", "sort: relevance, downloads, follows, newest, updated")
	f.StringVar(&category, "category", "", "filter by category, e.g. optimization or hud")
	return cmd
}

// compactCount renders large numbers as 1.2M / 45k.
func compactCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%dk", n/1000)
	default:
		return fmt.Sprint(n)
	}
}
