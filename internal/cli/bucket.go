package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/manifest"
	"github.com/aascer39/spcli/internal/repo"
	"github.com/aascer39/spcli/internal/ui"
)

func newBucketCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bucket",
		Short: "管理个人 bucket 仓库与本机 Scoop 的同步",
	}

	var noPush bool
	syncCmd := &cobra.Command{
		Use:   "sync",
		Short: "拉取仓库、刷新 README 软件表并执行 scoop update",
		RunE: func(cmd *cobra.Command, args []string) error {
			lock, err := repo.AcquireLock()
			if err != nil {
				return fail(5, err)
			}
			defer lock.Release()

			if err := st.repo.Ensure(); err != nil {
				return fail(5, err)
			}
			if err := st.repo.Pull(); err != nil {
				return fail(5, err)
			}

			readme := filepath.Join(st.repo.Dir, "README.md")
			bucketDir := filepath.Join(st.repo.Dir, "bucket")
			changed, err := manifest.SyncReadme(readme, bucketDir)
			if err != nil {
				return fail(4, err)
			}
			if changed {
				if err := st.repo.Add("README.md"); err != nil {
					return fail(5, err)
				}
				if err := st.repo.Commit("docs(bucket): sync README app table"); err != nil {
					return fail(5, err)
				}
				if noPush {
					fmt.Println("README 已更新（未推送，--no-push）")
				} else if err := st.repo.Push(); err != nil {
					return fail(5, err)
				} else {
					fmt.Println("README 已更新并推送")
				}
			}

			if err := st.runner.Stream("scoop", "update"); err != nil {
				return fail(3, fmt.Errorf("scoop update 失败: %w", err))
			}
			fmt.Println("bucket 同步完成")
			return nil
		},
	}
	syncCmd.Flags().BoolVar(&noPush, "no-push", false, "README 有变化时不推送")

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "查看本地仓库、远端与 Scoop bucket 的同步状态",
		RunE: func(cmd *cobra.Command, args []string) error {
			personal := st.cfg.Bucket.Name
			info := map[string]any{
				"bucket":       personal,
				"repo_url":     st.cfg.Bucket.Repo,
				"local_path":   st.repo.Dir,
				"clone_exists": st.repo.Exists(),
				"scoop_root":   st.sc.Root,
				"registered":   st.sc.HasBucket(personal),
			}
			if st.repo.Exists() {
				info["branch"] = st.repo.CurrentBranch()
				info["head"] = st.repo.Head()
				dirty, _ := st.repo.IsDirty()
				info["dirty"] = dirty
				if err := st.repo.Fetch(); err == nil {
					info["remote_head"] = st.repo.RemoteHead()
				} else {
					info["remote_head"] = ""
				}
				entries, _ := os.ReadDir(filepath.Join(st.repo.Dir, "bucket"))
				count := 0
				for _, e := range entries {
					if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
						count++
					}
				}
				info["clone_manifests"] = count
			}
			if st.sc.HasBucket(personal) {
				info["scoop_manifests"] = len(st.sc.ManifestNames(personal))
				if out, err := st.runner.RunDir(st.sc.BucketDir(personal), "git", "rev-parse", "--short", "HEAD"); err == nil {
					info["scoop_head"] = out
				}
			}

			if st.jsonOut {
				return ui.JSON(os.Stdout, info)
			}

			c := st.color
			line := func(k string, v any) {
				fmt.Printf("%-18s %v\n", k+":", v)
			}
			line("bucket", personal)
			line("仓库地址", st.cfg.Bucket.Repo)
			line("本地仓库", st.repo.Dir)
			if st.repo.Exists() {
				line("分支", st.repo.CurrentBranch())
				line("本地 HEAD", st.repo.Head())
				if rh, ok := info["remote_head"].(string); ok && rh != "" {
					if rh == st.repo.Head() {
						fmt.Printf("%-18s %s %s\n", "远端 HEAD:", rh, ui.Green(c, "(同步)"))
					} else {
						fmt.Printf("%-18s %s %s\n", "远端 HEAD:", rh, ui.Yellow(c, "(不一致，可执行 scoop-sp bucket sync)"))
					}
				}
				if dirty, _ := info["dirty"].(bool); dirty {
					line("工作区", ui.Yellow(c, "有未提交改动"))
				} else {
					line("工作区", "干净")
				}
				line("仓库清单数", info["clone_manifests"])
			} else {
				line("本地仓库", ui.Red(c, "不存在（执行 scoop-sp bucket sync 克隆）"))
			}
			if st.sc.HasBucket(personal) {
				line("Scoop bucket", fmt.Sprintf("已注册（%d 个清单，HEAD %v）", info["scoop_manifests"], info["scoop_head"]))
			} else {
				line("Scoop bucket", ui.Red(c, "未注册"))
			}
			return nil
		},
	}

	cmd.AddCommand(syncCmd, statusCmd, newBucketListCmd())
	return cmd
}

type bucketListRow struct {
	Name           string `json:"name"`
	Source         string `json:"source"`
	Updated        string `json:"updated"`
	Manifests      int    `json:"manifests"`
	Git            bool   `json:"git"`
	Path           string `json:"path"`
	SourceUnknown  bool   `json:"sourceUnknown,omitempty"`
	UpdatedUnknown bool   `json:"updatedUnknown,omitempty"`
}

func newBucketListCmd() *cobra.Command {
	var official bool
	cmd := &cobra.Command{
		Use:         "list",
		Short:       "列出本机已注册的 bucket（仅读取本地信息）",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{"localQuery": "true"},
		Long: `列出本机已注册的 bucket，输出 Name、Source、Updated 与 Manifests。

仅读取本地信息，不执行 fetch、pull 或 scoop update：
- Git 仓库的 Source 取 remote.origin.url，Updated 取最后一次提交的作者时间（%aI）；
- 普通目录的 Source 为本地路径，Updated 为清单目录修改时间；
- 无法确认来源或更新时间时标记为 unknown，不会用目录时间冒充提交时间；
- 支持 junction/符号链接指向的现代与旧式 bucket 根目录（含嵌套清单），
  输出保留原链接路径；不会递归跟随嵌套链接，无法读取的链接会报错。

使用 --official 显式调用官方 scoop bucket list（不支持 --json）。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if official {
				if st.jsonOut {
					return fail(2, fmt.Errorf("--official 不支持 --json"))
				}
				if err := st.runner.Stream("scoop", "bucket", "list"); err != nil {
					return fail(execx.ExitCode(err), fmt.Errorf("scoop bucket list 失败"))
				}
				return nil
			}

			start := time.Now()
			infos, err := st.sc.ListBuckets()
			if err != nil {
				return fail(5, err)
			}
			if st.verbose {
				fmt.Fprintf(os.Stderr, "bucket list: total=%s (parallel)\n", time.Since(start))
				for _, info := range infos {
					fmt.Fprintf(os.Stderr, "  %s: manifests=%s metadata=%s\n", info.Name, info.ManifestTime, info.MetadataTime)
				}
			}
			rows := make([]bucketListRow, 0, len(infos))
			table := make([][]string, 0, len(infos))
			for _, info := range infos {
				updated := ""
				if !info.UpdatedUnknown && !info.Updated.IsZero() {
					updated = info.Updated.Local().Format("2006-01-02 15:04:05")
				}
				rows = append(rows, bucketListRow{
					Name:           info.Name,
					Source:         info.Source,
					Updated:        updated,
					Manifests:      info.Manifests,
					Git:            info.Git,
					Path:           info.Path,
					SourceUnknown:  info.SourceUnknown,
					UpdatedUnknown: info.UpdatedUnknown,
				})
				src := info.Source
				if info.SourceUnknown || src == "" {
					src = "unknown"
				}
				if updated == "" {
					updated = "unknown"
				}
				table = append(table, []string{info.Name, src, updated, fmt.Sprintf("%d", info.Manifests)})
			}
			if st.jsonOut {
				return ui.JSON(os.Stdout, rows)
			}
			if len(table) == 0 {
				fmt.Println("没有已安装的 bucket")
				return nil
			}
			ui.Table(os.Stdout, []string{"Name", "Source", "Updated", "Manifests"}, table)
			return nil
		},
	}
	cmd.Flags().BoolVar(&official, "official", false, "显式调用官方 scoop bucket list")
	return cmd
}
