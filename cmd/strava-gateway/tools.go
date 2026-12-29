package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/MrCodeEU/glucava/internal/strava"
)

// selectors returns the built-in page selectors, preceded by any from
// GATEWAY_STRAVA_SELECTOR_DESCRIPTION and _SAVE (JSON arrays of CSS selectors),
// for when Strava changes its markup.
func selectors(getenv func(string) string) (strava.Selectors, error) {
	sel := strava.Selectors{
		Description: append([]string(nil), strava.DefaultSelectors.Description...),
		Save:        append([]string(nil), strava.DefaultSelectors.Save...),
	}
	for name, dst := range map[string]*[]string{
		"GATEWAY_STRAVA_SELECTOR_DESCRIPTION": &sel.Description,
		"GATEWAY_STRAVA_SELECTOR_SAVE":        &sel.Save,
	} {
		raw := strings.TrimSpace(getenv(name))
		if raw == "" {
			continue
		}
		var extra []string
		if err := json.Unmarshal([]byte(raw), &extra); err != nil {
			return sel, fmt.Errorf(`%s must be a JSON array of CSS selectors, e.g. ["textarea.notes"]: %w`, name, err)
		}
		for _, s := range extra {
			if strings.TrimSpace(s) == "" {
				return sel, fmt.Errorf("%s contains an empty selector", name)
			}
		}
		*dst = append(extra, *dst...) // overrides first, built-ins stay as fallback
	}
	return sel, nil
}

// The commands below are dry runs: none of them changes anything on Strava.

func (a *app) checkCommand() *cobra.Command {
	var htmlFile, probeShot string
	var probePhoto, fullDesc bool
	check := &cobra.Command{
		Use: "check [activity-id]", Short: "Dry run: test the session, or inspect an activity's edit page without saving",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w, err := a.writer()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if len(args) == 0 {
				if err := w.CheckSession(ctx); err != nil {
					return err
				}
				fmt.Println("session OK: Strava accepts the stored cookies")
				return nil
			}
			if probePhoto {
				return runPhotoProbe(ctx, w, args[0], probeShot)
			}
			rep, err := w.Inspect(ctx, args[0], htmlFile != "")
			if err != nil {
				return err
			}
			fmt.Print(rep)
			if fullDesc {
				fmt.Printf("\nfull description (%d bytes):\n%q\n", len(rep.Description), rep.Description)
			}
			if htmlFile != "" && rep.HTML != "" {
				if err := os.WriteFile(htmlFile, []byte(rep.HTML), 0o600); err != nil {
					return err
				}
				fmt.Printf("\npage source written to %s (contains your activity data)\n", htmlFile)
			}
			if rep.LoggedIn && rep.DescriptionSelector == "" {
				return fmt.Errorf("description field not found")
			}
			return nil
		},
	}
	check.Flags().StringVar(&htmlFile, "html", "", "write the edit page source to this file")
	check.Flags().BoolVar(&probePhoto, "photo", false, "dry run of the chart photo upload: choose a small test image in the uploader, report what the page does, never save (the uploader may still send the file to Strava)")
	check.Flags().StringVar(&probeShot, "screenshot", "", "with --photo: write a screenshot of the page after the upload attempt to this file")
	check.Flags().BoolVar(&fullDesc, "full", false, "print the whole description text, quoted, not just its length")
	return check
}

func (a *app) listCommand() *cobra.Command {
	var raw bool
	list := &cobra.Command{
		Use: "list", Short: "Dry run: the newest training log entries", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := a.writer()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			body, err := w.FetchRecentRaw(ctx, 20)
			if err != nil {
				return err
			}
			if raw {
				var pretty any
				if json.Unmarshal(body, &pretty) == nil {
					enc := json.NewEncoder(os.Stdout)
					enc.SetIndent("", "  ")
					return enc.Encode(pretty)
				}
				fmt.Println(string(body))
				return nil
			}
			acts, err := strava.ParseTrainingActivities(body, time.Local)
			if err != nil {
				return err
			}
			if len(acts) == 0 {
				fmt.Println("no activities parsed; run with --raw to see the response")
			}
			for _, a := range acts {
				fmt.Printf("%s\t%s\t%s\t%s\t%s\n", a.StravaID, a.Start.Local().Format("2006-01-02 15:04"), a.Duration, a.Sport, a.Name)
			}
			return nil
		},
	}
	list.Flags().BoolVar(&raw, "raw", false, "print the raw JSON response")
	return list
}

func (a *app) probeCommand() *cobra.Command {
	return &cobra.Command{
		Use: "probe [activity-id]", Short: "Read-only: which data the web session serves (key names, not values)",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w, err := a.writer()
			if err != nil {
				return err
			}
			var id string
			if len(args) == 1 {
				id = args[0]
			}
			return w.Probe(cmd.Context(), id, cmd.OutOrStdout())
		},
	}
}

func (a *app) statusCommand() *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Show the stored cookie names and expiry (never the values)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sealed, ok, err := a.store.Get(cmd.Context(), cookiesKey)
			if err != nil {
				return err
			}
			if !ok {
				fmt.Println("no cookies stored")
				return nil
			}
			raw, err := a.cipher.Open(cookiesKey, sealed)
			if err != nil {
				return err
			}
			list, err := strava.DecodeCookies(raw)
			if err != nil {
				return err
			}
			fmt.Printf("%d cookies, session cookie present: %v\n", len(list), strava.HasSession(list))
			for _, c := range list {
				exp := "session"
				if !c.Expires.IsZero() {
					exp = c.Expires.Format(time.RFC3339)
				}
				fmt.Printf("  %s\texpires: %s\n", c.Name, exp)
			}
			return nil
		},
	}
}
