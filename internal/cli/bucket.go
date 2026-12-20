package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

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

	cmd.AddCommand(syncCmd, statusCmd)
	return cmd
}
