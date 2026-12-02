package cdn

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mizbancloud/cli/pkg/api"
	"github.com/mizbancloud/cli/pkg/confirm"
	"github.com/mizbancloud/cli/pkg/output"
)

// customPage is one CDN error or challenge page. Set and delete use the section name
// (e504, e403waf, …); the GET response reports the same page under its field name (page_504, …).
type customPage struct {
	Section string // name in set/delete requests
	Field   string // field in the GET response
	Title   string
}

// customPageList is the API contract of /v1/cdn/ng/domains/{id}/custom-pages (OpenAPI cdn.json).
var customPageList = []customPage{
	{"e504", "page_504", "504 Gateway Timeout"},
	{"e502", "page_502", "502 Bad Gateway"},
	{"e429", "page_429", "429 Too Many Requests (rate limit)"},
	{"e403", "page_403", "403 Forbidden"},
	{"e403waf", "page_403_waf", "403 blocked by the WAF"},
	{"e403iprestrict", "page_403_restriction_based_ip", "403 blocked by an IP/country rule"},
	{"challenge", "page_cookie_js", "Cookie/JavaScript challenge"},
	{"maintenance_mode", "maintenance_mode", "Maintenance mode"},
	{"captcha_page", "page_captcha", "CAPTCHA challenge"},
}

// captchaDirective must appear in a custom CAPTCHA page; the CDN replaces it with the CAPTCHA box.
const captchaDirective = "__mc_captcha_box__"

func customPageNames() string {
	names := make([]string, len(customPageList))
	for i, p := range customPageList {
		names[i] = p.Section
	}
	return strings.Join(names, ", ")
}

// resolveCustomPage accepts a section name (e403waf) or, for the plain status pages, a code (403).
func resolveCustomPage(page string) (customPage, error) {
	page = strings.TrimSpace(strings.ToLower(page))
	for _, p := range customPageList {
		if page == p.Section || "e"+page == p.Section {
			return p, nil
		}
	}
	return customPage{}, fmt.Errorf("unknown page %q (valid: %s; 504, 502, 429 and 403 also work)", page, customPageNames())
}

func NewCustomPagesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "custom-pages",
		Aliases: []string{"pages", "error-pages"},
		Short:   "Manage custom error and challenge pages",
		Long: "Configure custom HTML for the CDN error pages (504, 502, 429, 403, WAF and IP blocks), the challenge and\n" +
			"CAPTCHA pages and maintenance mode. The domain's plan must include custom pages.\n\nPages: " + customPageNames(),
	}

	cmd.AddCommand(newCustomPagesGetCmd())
	cmd.AddCommand(newCustomPagesSetCmd())
	cmd.AddCommand(newCustomPagesDeleteCmd())

	return cmd
}

func newCustomPagesGetCmd() *cobra.Command {
	var domainID int

	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show which pages are customised",
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()
			resp, err := client.Get(fmt.Sprintf("/v1/cdn/ng/domains/%d/custom-pages", domainID))
			if err != nil {
				return err
			}

			if output.IsJSON(cmd) {
				return output.JSON(cmd, resp.Data)
			}

			var pages map[string]any
			if err := json.Unmarshal(resp.Data, &pages); err != nil {
				return fmt.Errorf("failed to parse pages: %w", err)
			}

			fmt.Printf("%-18s %-38s %s\n", "PAGE", "SHOWN FOR", "STATUS")
			fmt.Println(strings.Repeat("-", 66))
			for _, p := range customPageList {
				status := "Default"
				if v, ok := pages[p.Field].(string); ok && strings.TrimSpace(v) != "" {
					status = "Custom"
				}
				fmt.Printf("%-18s %-38s %s\n", p.Section, p.Title, status)
			}
			return nil
		},
	}

	cmd.Flags().IntVar(&domainID, "domain", 0, "Domain ID")
	cmd.MarkFlagRequired("domain")

	return cmd
}

func newCustomPagesSetCmd() *cobra.Command {
	var domainID int
	var page, htmlContent, htmlFile string

	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set the custom HTML of one page",
		Long: "Upload custom HTML for one page. Pages: " + customPageNames() + ".\n" +
			"For the plain status pages the code works too (--page 403). The CAPTCHA page must contain " + captchaDirective + ".",
		Example: "  mizban custom-pages set --domain 123 --page e403waf --file blocked.html\n" +
			"  mizban custom-pages set --domain 123 --page 504 --html '<h1>Back soon</h1>'",
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveCustomPage(page)
			if err != nil {
				return err
			}
			if (htmlContent == "") == (htmlFile == "") {
				return fmt.Errorf("give the page HTML with exactly one of --html or --file")
			}
			if htmlFile != "" {
				raw, err := os.ReadFile(htmlFile)
				if err != nil {
					return fmt.Errorf("reading %s: %w", htmlFile, err)
				}
				htmlContent = string(raw)
			}
			if strings.TrimSpace(htmlContent) == "" {
				return fmt.Errorf("the page HTML is empty")
			}
			if p.Section == "captcha_page" && !strings.Contains(htmlContent, captchaDirective) {
				return fmt.Errorf("the CAPTCHA page must contain %s (the CDN puts the CAPTCHA box there)", captchaDirective)
			}

			client := api.NewClient()
			resp, err := client.Post(fmt.Sprintf("/v1/cdn/ng/domains/%d/custom-pages", domainID), map[string]string{p.Section: htmlContent})
			if err != nil {
				return err
			}

			return output.Done(cmd, fmt.Sprintf("Custom page %s (%s) saved", p.Section, p.Title), resp.Data)
		},
	}

	cmd.Flags().IntVar(&domainID, "domain", 0, "Domain ID")
	cmd.Flags().StringVar(&page, "page", "", "Page: "+customPageNames())
	cmd.Flags().StringVar(&htmlContent, "html", "", "HTML content of the page")
	cmd.Flags().StringVar(&htmlFile, "file", "", "Read the HTML content from this file")
	// --code is the old name of --page (it took 403, 502, 504)
	cmd.Flags().StringVar(&page, "code", "", "Alias of --page")
	_ = cmd.Flags().MarkHidden("code")
	cmd.MarkFlagRequired("domain")
	cmd.MarkFlagsOneRequired("page", "code")

	return cmd
}

func newCustomPagesDeleteCmd() *cobra.Command {
	var domainID int
	var page string

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Remove the custom HTML of one page (the default page is shown again)",
		Long:  "Remove the custom HTML of one page. Pages: " + customPageNames() + ".",
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveCustomPage(page)
			if err != nil {
				return err
			}

			if err := confirm.Destructive(cmd, fmt.Sprintf("remove the custom %s page (%s) of domain %d", p.Section, p.Title, domainID), p.Section); err != nil {
				return err
			}

			client := api.NewClient()
			q := url.Values{"section": {p.Section}}
			resp, err := client.Delete(fmt.Sprintf("/v1/cdn/ng/domains/%d/custom-pages?%s", domainID, q.Encode()))
			if err != nil {
				return err
			}

			return output.Done(cmd, fmt.Sprintf("Custom page %s removed; the default page is shown again", p.Section), resp.Data)
		},
	}

	cmd.Flags().IntVar(&domainID, "domain", 0, "Domain ID")
	cmd.Flags().StringVar(&page, "page", "", "Page: "+customPageNames())
	cmd.Flags().StringVar(&page, "code", "", "Alias of --page")
	_ = cmd.Flags().MarkHidden("code")
	cmd.MarkFlagRequired("domain")
	cmd.MarkFlagsOneRequired("page", "code")

	confirm.AddFlags(cmd)

	return cmd
}
