package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/clean"
	"github.com/aascer39/spcli/internal/ui"
)

func newCleanCmd() *cobra.Command {
	var dryRun, yes bool
	var keep int
	cmd := &cobra.Command{
		Use:   "clean [cache|apps|all]",
		Short: "清理 Scoop 下载缓存与旧版本目录",
		Long: `清理 Scoop 管理的冗余文件：

  cache   清理 <scoop root>\cache 下的下载缓存（--keep N 保留最近 N 个文件）
  apps    清理已安装软件的旧版本目录（执行 scoop cleanup *）
  all     两者都做（默认）

不会触碰 persist/、shims/ 与 buckets/ 中的文件。`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := "all"
			if len(args) == 1 {
				mode = strings.ToLower(args[0])
			}
			if mode != "cache" && mode != "apps" && mode != "all" {
				return fail(2, fmt.Errorf("未知清理类型: %s（可选 cache / apps / all）", mode))
			}
			c := st.color

			// Build plans first so the user sees exactly what will happen.
			var cacheRemove []clean.FileEntry
			var cacheFreed int64
			if mode == "cache" || mode == "all" {
				remove, freed, _, err := clean.CachePlan(st.sc.Root, keep)
				if err != nil {
					return fail(5, err)
				}
				cacheRemove, cacheFreed = remove, freed
			}
			var oldVersions []clean.OldVersion
			var appsFreed int64
			if mode == "apps" || mode == "all" {
				plan, freed, err := clean.OldVersionPlan(st.sc.Root)
				if err != nil {
					return fail(5, err)
				}
				oldVersions, appsFreed = plan, freed
			}

			if mode == "cache" || mode == "all" {
				fmt.Printf("缓存目录: %s\n", st.sc.CacheDir())
				if len(cacheRemove) == 0 {
					fmt.Println("  没有需要清理的缓存文件")
				} else {
					rows := make([][]string, 0, len(cacheRemove))
					for _, f := range cacheRemove {
						rows = append(rows, []string{clean.HumanBytes(f.Size), f.ModTime.Format("2006-01-02 15:04"), shortText(f.Path, 70)})
					}
					ui.Table(os.Stdout, []string{"Size", "Modified", "File"}, rows)
					fmt.Printf("  共 %d 个文件，可释放 %s\n", len(cacheRemove), clean.HumanBytes(cacheFreed))
				}
			}

			if mode == "apps" || mode == "all" {
				if len(oldVersions) == 0 {
					fmt.Println("旧版本目录: 没有需要清理的旧版本")
				} else {
					fmt.Println("旧版本目录:")
					rows := make([][]string, 0, len(oldVersions))
					for _, v := range oldVersions {
						rows = append(rows, []string{v.App, v.Version, clean.HumanBytes(v.Size), shortText(v.Path, 60)})
					}
					ui.Table(os.Stdout, []string{"App", "Version", "Size", "Path"}, rows)
					fmt.Printf("  共 %d 个旧版本，可释放 %s\n", len(oldVersions), clean.HumanBytes(appsFreed))
				}
			}

			total := cacheFreed + appsFreed
			if dryRun {
				fmt.Printf("%s 预览模式（--dry-run），预计可释放 %s，未做任何修改\n", ui.Cyan(c, "i"), clean.HumanBytes(total))
				return nil
			}

			if len(cacheRemove) == 0 && len(oldVersions) == 0 {
				fmt.Println("没有需要清理的内容")
				return nil
			}
			if !yes && !ui.Confirm(fmt.Sprintf("确认清理以上内容（预计释放 %s）？", clean.HumanBytes(total))) {
				fmt.Println("已取消")
				return nil
			}

			if mode == "cache" || mode == "all" {
				for _, f := range cacheRemove {
					if err := os.Remove(f.Path); err != nil && !os.IsNotExist(err) {
						fmt.Fprintf(os.Stderr, "%s 删除失败 %s: %v\n", ui.Yellow(c, "!"), f.Path, err)
					}
				}
				fmt.Printf("%s 已清理缓存，释放 %s\n", ui.Green(c, "✓"), clean.HumanBytes(cacheFreed))
			}
			if mode == "apps" || mode == "all" {
				if err := st.runner.Stream("scoop", "cleanup", "*"); err != nil {
					return fail(3, fmt.Errorf("scoop cleanup 失败: %w", err))
				}
				fmt.Printf("%s 已清理旧版本目录，预计释放 %s\n", ui.Green(c, "✓"), clean.HumanBytes(appsFreed))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "只预览，不删除")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "跳过确认")
	cmd.Flags().IntVar(&keep, "keep", 0, "cache 保留最近 N 个文件")
	return cmd
}
