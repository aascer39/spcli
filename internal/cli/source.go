package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

func newSourceCmd() *cobra.Command {
	var all, dryRun, runUpdate, yes bool
	cmd := &cobra.Command{
		Use:     "source [app] [bucket]",
		Aliases: []string{"upstream"},
		Short:   "查看或切换已安装软件的上游 bucket",
		Long: `查看或切换已安装软件的上游 bucket（不重装软件）。

  scoop-sp source                     列出已安装软件及其上游 bucket
  scoop-sp source nu                  查看 nu 的上游与提供它的 bucket
  scoop-sp source nu aascer           把 nu 的上游切换到 aascer
  scoop-sp source --all aascer        把目标 bucket 中有的已安装软件全部切换过去
  scoop-sp source nu aascer --update  切换后立即执行 scoop update nu

切换会修改当前版本的 scoop-install.json 或旧版 install.json，将 bucket
设为新来源并移除 url。启用 NO_JUNCTION 时按安装元数据选择版本目录。
下次执行 scoop update <app> 时会从新来源拉取清单和安装包。`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case all:
				if len(args) != 1 {
					return fail(2, fmt.Errorf("--all 需要且只能指定一个目标 bucket，例如: scoop-sp source --all aascer"))
				}
				return runSourceAll(args[0], dryRun, runUpdate, yes)
			case len(args) == 0:
				return showSourceList()
			case len(args) == 1:
				return showSourceApp(args[0])
			default:
				return switchSourceApp(args[0], args[1], dryRun, runUpdate)
			}
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "切换所有在目标 bucket 中有清单的已安装软件（参数为目标 bucket）")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "只预览，不修改")
	cmd.Flags().BoolVar(&runUpdate, "update", false, "切换后执行 scoop update")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "配合 --all 跳过确认")
	return cmd
}

func validateTargetBucket(app, bucket string) error {
	if !st.sc.HasBucket(bucket) {
		return fmt.Errorf("bucket %s 不存在（已安装: %s）", bucket, strings.Join(st.sc.Buckets(), ", "))
	}
	if _, ok := st.sc.ManifestPath(bucket, app); !ok {
		return fmt.Errorf("bucket %s 中没有 %s 的清单", bucket, app)
	}
	return nil
}

func showSourceList() error {
	type row struct {
		App          string `json:"app"`
		Bucket       string `json:"bucket"`
		Architecture string `json:"architecture,omitempty"`
		Hold         bool   `json:"hold,omitempty"`
		URL          string `json:"url,omitempty"`
		Missing      bool   `json:"missing,omitempty"`
	}
	apps := st.sc.InstalledApps()
	readInfo := st.sc.InstallInfoSummaryReader()
	rows := make([]row, 0, len(apps))
	table := make([][]string, 0, len(apps))
	for _, app := range apps {
		info, err := readInfo(app)
		if err != nil {
			missing := errors.Is(err, scoop.ErrNoInstallInfo)
			if !missing {
				fmt.Fprintf(os.Stderr, "%s 读取 %s 元数据失败: %v\n", ui.Yellow(st.color, "!"), app, err)
			}
			rows = append(rows, row{App: app, Missing: missing})
			table = append(table, []string{app, "-", "-", "-"})
			continue
		}
		src := info.Source()
		if src == "" {
			src = "-"
		}
		hold := ""
		if info.Hold {
			hold = "yes"
		}
		rows = append(rows, row{App: app, Bucket: info.Bucket, Architecture: info.Architecture, Hold: info.Hold, URL: info.URL})
		table = append(table, []string{app, src, info.Architecture, hold})
	}
	if st.jsonOut {
		return ui.JSON(os.Stdout, rows)
	}
	if len(table) == 0 {
		terminal().Empty("没有已安装的软件")
		return nil
	}
	terminal().Table("软件来源", []string{"App", "Source", "Arch", "Hold"}, table)
	return nil
}

func showSourceApp(app string) error {
	info, err := st.sc.ReadInstallInfo(app)
	if err != nil {
		return fail(5, err)
	}
	candidates := st.sc.BucketsWithManifest(app)
	if st.jsonOut {
		return ui.JSON(os.Stdout, map[string]any{
			"app":          app,
			"bucket":       info.Bucket,
			"url":          info.URL,
			"architecture": info.Architecture,
			"hold":         info.Hold,
			"path":         info.Path,
			"candidates":   candidates,
		})
	}
	view := terminal()
	view.Section("软件来源")
	view.Field("App", app)
	src := info.Source()
	if src == "" {
		src = "-"
	}
	view.Field("Source", src)
	if info.URL != "" {
		view.Field("URL", info.URL)
	}
	view.Field("Architecture", info.Architecture)
	view.Field("Hold", info.Hold)
	view.Field("Metadata", info.Path)
	if len(candidates) == 0 {
		view.Field("提供该软件的 bucket", "（无）")
		return nil
	}
	marked := make([]string, 0, len(candidates))
	for _, b := range candidates {
		if b == info.Bucket {
			marked = append(marked, b+" (当前)")
		} else {
			marked = append(marked, b)
		}
	}
	view.Field("提供该软件的 bucket", strings.Join(marked, ", "))
	return nil
}

func switchSourceApp(app, bucket string, dryRun, runUpdate bool) error {
	if err := validateTargetBucket(app, bucket); err != nil {
		return fail(2, err)
	}
	info, err := st.sc.ReadInstallInfo(app)
	if err != nil {
		return fail(5, err)
	}
	from := info.Source()
	if from == "" {
		from = "-"
	}
	if dryRun {
		if info.Bucket == bucket && info.URL == "" {
			fmt.Printf("%s %s 已经来自 %s，无需切换\n", ui.Cyan(st.color, "i"), app, bucket)
			return nil
		}
		fmt.Printf("%s 预览: %s %s -> %s\n", ui.Cyan(st.color, "i"), app, from, bucket)
		return nil
	}
	old, changed, err := st.sc.SetInstallBucket(app, bucket)
	if err != nil {
		return fail(5, err)
	}
	if st.jsonOut {
		if err := ui.JSON(os.Stdout, map[string]any{
			"app":     app,
			"from":    old.Source(),
			"to":      bucket,
			"changed": changed,
			"path":    old.Path,
		}); err != nil {
			return err
		}
	} else if changed {
		fmt.Printf("%s %s 上游已切换: %s -> %s\n", ui.Green(st.color, "✓"), app, from, bucket)
		fmt.Printf("  已更新 %s\n", old.Path)
		fmt.Printf("  执行 scoop update %s 从新上游更新\n", app)
	} else {
		fmt.Printf("%s %s 已经来自 %s，无需切换\n", ui.Cyan(st.color, "i"), app, bucket)
	}
	if runUpdate && changed {
		if err := runScoopUpdate(app); err != nil {
			return fail(execx.ExitCode(err), fmt.Errorf("scoop update %s 失败", app))
		}
	}
	return nil
}

// runScoopUpdate runs `scoop update <apps>`. In JSON mode the command's
// output is sent to stderr so that stdout stays a single valid JSON document.
func runScoopUpdate(apps ...string) error {
	args := append([]string{"update"}, apps...)
	if !st.jsonOut {
		return st.runner.Stream("scoop", args...)
	}
	oldOut, oldErr := st.runner.Stdout, st.runner.Stderr
	st.runner.Stdout, st.runner.Stderr = os.Stderr, os.Stderr
	defer func() {
		st.runner.Stdout, st.runner.Stderr = oldOut, oldErr
	}()
	return st.runner.Stream("scoop", args...)
}

func runSourceAll(bucket string, dryRun, runUpdate, yes bool) error {
	if !st.sc.HasBucket(bucket) {
		return fail(2, fmt.Errorf("bucket %s 不存在（已安装: %s）", bucket, strings.Join(st.sc.Buckets(), ", ")))
	}
	var plans []sourceAllPlan
	var skipped []string
	hasManifest := st.sc.BucketManifestLookup(bucket)
	readInfo := st.sc.InstallInfoSummaryReader()
	for _, app := range st.sc.InstalledApps() {
		if !hasManifest(app) {
			skipped = append(skipped, app)
			continue
		}
		info, err := readInfo(app)
		if err != nil {
			skipped = append(skipped, app)
			continue
		}
		if info.Bucket == bucket && info.URL == "" {
			continue
		}
		plans = append(plans, sourceAllPlan{App: app, From: info.Source(), To: bucket, Changed: true})
	}
	if st.jsonOut {
		if dryRun {
			return ui.JSON(os.Stdout, map[string]any{
				"bucket": bucket, "dry_run": true, "plans": plans, "skipped": skipped,
			})
		}
		if len(plans) > 0 && !yes && !ui.Confirm(st.color, fmt.Sprintf("确认把以上 %d 个软件的上游切换到 %s？", len(plans), bucket)) {
			return ui.JSON(os.Stdout, map[string]any{
				"bucket": bucket, "cancelled": true, "plans": plans, "skipped": skipped,
			})
		}
		return applySourceAll(bucket, plans, skipped, runUpdate)
	}
	if len(plans) == 0 {
		fmt.Printf("没有需要切换到 %s 的已安装软件\n", bucket)
		if len(skipped) > 0 {
			fmt.Printf("跳过（缺少元数据或目标 bucket 无清单）: %s\n", strings.Join(skipped, ", "))
		}
		return nil
	}
	rows := make([][]string, 0, len(plans))
	for _, p := range plans {
		from := p.From
		if from == "" {
			from = "-"
		}
		rows = append(rows, []string{p.App, from, p.To})
	}
	terminal().Table("切换预览", []string{"App", "From", "To"}, rows)
	if len(skipped) > 0 {
		fmt.Printf("跳过（缺少元数据或目标 bucket 无清单）: %s\n", strings.Join(skipped, ", "))
	}
	if dryRun {
		fmt.Printf("%s 预览模式（--dry-run），未做任何修改\n", ui.Cyan(st.color, "i"))
		return nil
	}
	if !yes && !ui.Confirm(st.color, fmt.Sprintf("确认把以上 %d 个软件的上游切换到 %s？", len(plans), bucket)) {
		terminal().Empty("已取消")
		return nil
	}
	return applySourceAll(bucket, plans, skipped, runUpdate)
}

type sourceAllPlan struct {
	App     string `json:"app"`
	From    string `json:"from"`
	To      string `json:"to"`
	Changed bool   `json:"changed"`
}

func applySourceAll(bucket string, plans []sourceAllPlan, skipped []string, runUpdate bool) error {
	var updated []string
	var failed []string
	for _, p := range plans {
		if _, _, err := st.sc.SetInstallBucket(p.App, bucket); err != nil {
			failed = append(failed, p.App)
			if !st.jsonOut {
				fmt.Fprintf(os.Stderr, "%s 切换 %s 失败: %v\n", ui.Yellow(st.color, "!"), p.App, err)
			}
			continue
		}
		updated = append(updated, p.App)
		if !st.jsonOut {
			fmt.Printf("%s %s -> %s\n", ui.Green(st.color, "✓"), p.App, bucket)
		}
	}
	if st.jsonOut {
		if updated == nil {
			updated = []string{}
		}
		if failed == nil {
			failed = []string{}
		}
		if err := ui.JSON(os.Stdout, map[string]any{
			"bucket": bucket, "applied": updated, "failed": failed, "plans": plans, "skipped": skipped,
		}); err != nil {
			return err
		}
	}
	if runUpdate && len(updated) > 0 {
		if err := runScoopUpdate(updated...); err != nil {
			return fail(execx.ExitCode(err), fmt.Errorf("scoop update 失败"))
		}
	}
	if len(failed) > 0 {
		return fail(5, fmt.Errorf("以下软件切换失败: %s", strings.Join(failed, ", ")))
	}
	return nil
}
