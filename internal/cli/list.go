package cli

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

type listRow struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	LatestVersion string `json:"latestVersion,omitempty"`
	Source        string `json:"source"`
	Updated       string `json:"updated"`
	Info          string `json:"info"`
	Global        bool   `json:"global,omitempty"`
	Hold          bool   `json:"hold,omitempty"`
	Deprecated    bool   `json:"deprecated,omitempty"`
	Failed        bool   `json:"failed,omitempty"`
	Removed       bool   `json:"removed,omitempty"`
	Outdated      bool   `json:"outdated,omitempty"`
	Unknown       bool   `json:"unknown,omitempty"`
	Error         string `json:"error,omitempty"`
	Architecture  string `json:"architecture,omitempty"`
	Bucket        string `json:"bucket,omitempty"`
	URL           string `json:"url,omitempty"`
}

func newListCmd() *cobra.Command {
	var outdated, official, noUpdate bool
	cmd := &cobra.Command{
		Use:         "list [query]",
		Short:       "列出已安装软件（--outdated 只显示可更新的）",
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{"localQuery": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			query := ""
			if len(args) == 1 {
				query = args[0]
			}
			if official {
				if st.jsonOut {
					return fail(2, fmt.Errorf("--official 不支持 --json"))
				}
				if outdated {
					return fail(2, fmt.Errorf("--official 不支持 --outdated"))
				}
				scoopArgs := []string{"list"}
				if query != "" {
					scoopArgs = append(scoopArgs, query)
				}
				if err := st.runner.Stream("scoop", scoopArgs...); err != nil {
					return fail(execx.ExitCode(err), fmt.Errorf("scoop list 失败"))
				}
				return nil
			}

			var re *regexp.Regexp
			if query != "" {
				compiled, err := regexp.Compile("(?i)" + query)
				if err != nil {
					return fail(2, fmt.Errorf("无效的查询正则 %q: %w", query, err))
				}
				re = compiled
			}

			rows := make([]listRow, 0)
			table := make([][]string, 0)
			if !outdated {
				apps, err := st.sc.ListApps()
				if err != nil {
					return fail(5, err)
				}
				for _, a := range apps {
					if re != nil && !re.MatchString(a.Name) {
						continue
					}
					updated := ""
					if !a.Updated.IsZero() {
						updated = a.Updated.Format("2006-01-02 15:04:05")
					}
					errMsg := ""
					if a.InfoErr != nil {
						errMsg = a.InfoErr.Error()
					}
					row := listRow{
						Name:         a.Name,
						Version:      a.Version,
						Source:       a.Source,
						Updated:      updated,
						Info:         strings.Join(listAppInfo(a), ", "),
						Global:       a.Global,
						Hold:         a.Hold,
						Deprecated:   a.Deprecated,
						Failed:       a.Failed,
						Unknown:      a.InfoErr != nil,
						Error:        errMsg,
						Architecture: a.Architecture,
						Bucket:       a.Bucket,
						URL:          a.URL,
					}
					rows = append(rows, row)
					src := a.Source
					if src == "" {
						src = "-"
					}
					table = append(table, []string{a.Name, a.Version, src, updated, row.Info})
				}
			} else {
				if !noUpdate && !st.jsonOut {
					refreshBuckets()
				}
				statuses, err := st.sc.ListStatuses(scoop.StatusOptions{Offline: true})
				if err != nil {
					return fail(5, err)
				}
				for _, s := range statuses {
					if re != nil && !re.MatchString(s.Name) {
						continue
					}
					if !s.Outdated {
						continue
					}
					updated := ""
					if !s.Updated.IsZero() {
						updated = s.Updated.Format("2006-01-02 15:04:05")
					}
					row := listRow{
						Name:          s.Name,
						Version:       s.InstalledVersion,
						LatestVersion: s.LatestVersion,
						Source:        s.Source,
						Updated:       updated,
						Info:          strings.Join(listStatusInfo(s), ", "),
						Global:        s.Global,
						Hold:          s.Hold,
						Deprecated:    s.Deprecated,
						Failed:        s.Failed,
						Removed:       s.Removed,
						Outdated:      s.Outdated,
						Unknown:       s.Unknown,
						Error:         s.Error,
						Architecture:  s.Architecture,
						Bucket:        s.Bucket,
						URL:           s.URL,
					}
					rows = append(rows, row)
					src := s.Source
					if src == "" {
						src = "-"
					}
					table = append(table, []string{s.Name, s.InstalledVersion + " -> " + s.LatestVersion, src, updated, row.Info})
				}
			}
			if st.jsonOut {
				return ui.JSON(os.Stdout, rows)
			}
			if len(table) == 0 {
				switch {
				case outdated:
					terminal().Empty("没有可更新的软件")
				case query != "":
					terminal().Empty("没有匹配的软件")
				default:
					terminal().Empty("没有已安装的软件")
				}
				return nil
			}
			title := "已安装软件"
			if outdated {
				title = "可更新的软件"
			}
			terminal().Table(title, []string{"Name", "Version", "Source", "Updated", "Info"}, table)
			if outdated {
				terminal().Next("运行 scoop-sp update <名称> 升级指定软件。")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&noUpdate, "no-update", false, "使用 --outdated 时跳过 bucket 同步")
	cmd.Flags().BoolVar(&outdated, "outdated", false, "只显示可更新的软件（本地清单判定，跳过远程/UNC 清单）")
	cmd.Flags().BoolVar(&official, "official", false, "调用官方 scoop list（不支持 --outdated / --json）")
	return cmd
}

func listAppInfo(a scoop.InstalledApp) []string {
	var info []string
	if a.Global {
		info = append(info, "Global install")
	}
	if a.Hold {
		info = append(info, "Held package")
	}
	if a.Deprecated {
		info = append(info, "Deprecated")
	}
	if a.Failed {
		info = append(info, "Install failed")
	}
	if a.InfoErr != nil {
		info = append(info, "Unknown", "Error: "+a.InfoErr.Error())
	}
	if a.Architecture != "" {
		info = append(info, "Architecture: "+a.Architecture)
	}
	return info
}

func listStatusInfo(s scoop.AppStatus) []string {
	var info []string
	if s.Global {
		info = append(info, "Global install")
	}
	if s.Hold {
		info = append(info, "Held package")
	}
	if s.Deprecated {
		info = append(info, "Deprecated")
	}
	if s.Removed {
		info = append(info, "Manifest removed")
	}
	if s.Failed {
		info = append(info, "Install failed")
	}
	if s.Outdated {
		info = append(info, "Outdated")
	}
	if s.Unknown {
		info = append(info, "Unknown")
	}
	if s.Error != "" {
		info = append(info, "Error: "+s.Error)
	}
	if s.Architecture != "" {
		info = append(info, "Architecture: "+s.Architecture)
	}
	return info
}
