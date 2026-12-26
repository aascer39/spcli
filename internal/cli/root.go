package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aascer39/spcli/internal/config"
	"github.com/aascer39/spcli/internal/execx"
	"github.com/aascer39/spcli/internal/repo"
	"github.com/aascer39/spcli/internal/scoop"
	"github.com/aascer39/spcli/internal/ui"
)

// Version is overridden at build time via -ldflags "-X ...cli.Version=...".
var Version = "0.1.10"

type exitErr struct {
	code int
	err  error
}

func (e *exitErr) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func fail(code int, err error) error { return &exitErr{code: code, err: err} }

type appState struct {
	cfgPath string

	cfg     *config.Config
	verbose bool
	jsonOut bool
	color   bool

	runner *execx.Runner
	sc     *scoop.Scoop
	repo   *repo.Repo
}

var st appState

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	cmd := newRootCmd()
	err := cmd.Execute()
	if err == nil {
		return 0
	}
	var ee *exitErr
	if errors.As(err, &ee) {
		if ee.err != nil {
			fmt.Fprintln(os.Stderr, "错误:", ee.err)
		}
		return ee.code
	}
	fmt.Fprintln(os.Stderr, "错误:", err)
	if strings.HasPrefix(err.Error(), "unknown command ") {
		return 2
	}
	return 1
}

// wrapUsageErrors maps cobra's positional-argument and flag parsing errors to
// the documented usage error exit code (2) instead of falling through to 1.
func wrapUsageErrors(cmd *cobra.Command) {
	if cmd.Args != nil {
		validate := cmd.Args
		cmd.Args = func(c *cobra.Command, args []string) error {
			if err := validate(c, args); err != nil {
				return fail(2, err)
			}
			return nil
		}
	}
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return fail(2, err)
	})
	for _, sub := range cmd.Commands() {
		wrapUsageErrors(sub)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "scoop-sp",
		Short:         "Scoop 个人 bucket 管理工具",
		SilenceUsage:  true,
		SilenceErrors: true,
		Long: `scoop-sp 是一个封装 Scoop、git 与 GitHub 的命令行工具。

它负责：
  - 一键安装软件、查看过期软件与更新
  - 清理 Scoop 下载缓存与旧版本
  - 把用户清单校验、补全版本/哈希后提交到个人 bucket 仓库
  - 同步个人 bucket 仓库与本机 Scoop

常用示例：
  scoop-sp doctor                      检查运行环境
  scoop-sp install nu                  一键安装软件
  scoop-sp uninstall nu                卸载软件
  scoop-sp hold nu                     锁定软件，阻止自动更新
  scoop-sp unhold nu                   解除锁定
  scoop-sp status                      查看可更新的软件
  scoop-sp self-update --check         检查 scoop-sp 自身是否有新版本
  scoop-sp self-update --yes           更新 scoop-sp 自身
  scoop-sp prefix nu                   输出已安装软件的路径
  scoop-sp which nu                    定位 Scoop shim 指向的文件
  scoop-sp info nu                     查看应用安装状态与本地清单信息
  scoop-sp bucket list                 列出本机已注册的 bucket
  scoop-sp clean all --dry-run         预览清理计划
  scoop-sp manifest add .\mytool.json  添加清单到个人仓库
  scoop-sp manifest add --github owner/repo  从 GitHub Release 自动生成清单
  scoop-sp manifest add extras/magpie-ai     从上游 bucket 拉取清单并跟踪
  scoop-sp manifest sync --all         同步上游清单修改
  scoop-sp source                      查看已安装软件的上游 bucket
  scoop-sp source nu aascer            切换 nu 的上游 bucket
  scoop-sp bucket sync                 同步仓库与本机 bucket

使用 "scoop-sp help <命令>" 查看某个命令的详细用法。`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Annotations["skipInit"] == "true" {
				return nil
			}
			return initState(cmd)
		},
	}
	root.PersistentFlags().StringVar(&st.cfgPath, "config", "", "配置文件路径（默认 "+config.Path()+"）")
	root.PersistentFlags().BoolVar(&st.verbose, "verbose", false, "打印执行的每条外部命令")
	root.PersistentFlags().BoolVar(&st.jsonOut, "json", false, "以 JSON 格式输出")

	root.AddCommand(
		newVersionCmd(),
		newAliasCmd(),
		newDoctorCmd(),
		newConfigCmd(),
		newBucketCmd(),
		newInstallCmd(),
		newUninstallCmd(),
		newHoldCmd(),
		newUnholdCmd(),
		newSearchCmd(),
		newListCmd(),
		newStatusCmd(),
		newPrefixCmd(),
		newWhichCmd(),
		newInfoCmd(),
		newUpdateCmd(),
		newSelfUpdateCmd(),
		newCleanCmd(),
		newManifestCmd(),
		newSourceCmd(),
	)
	wrapUsageErrors(root)
	return root
}

func normalizeProxy(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "none" {
		return ""
	}
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	return p
}

func isLocalQuery(cmd *cobra.Command) bool {
	return cmd != nil && cmd.Annotations["localQuery"] == "true"
}

func initState(cmd *cobra.Command) error {
	cfgPath := st.cfgPath
	if cfgPath == "" {
		cfgPath = config.Path()
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	runner := execx.New()
	runner.Verbose = st.verbose

	localOnly := isLocalQuery(cmd)
	var root string
	if localOnly {
		root = scoop.DetectRootLocal(cfg.Scoop.Root)
	} else {
		root = scoop.DetectRoot(runner, cfg.Scoop.Root)
	}
	sc := &scoop.Scoop{Root: root, Runner: runner}

	proxy := normalizeProxy(cfg.Network.Proxy)
	if proxy == "" {
		if localOnly {
			proxy = normalizeProxy(sc.ScoopProxyLocal())
		} else {
			proxy = normalizeProxy(sc.ScoopProxy())
		}
	}
	if proxy == "" {
		proxy = normalizeProxy(os.Getenv("HTTPS_PROXY"))
	}
	if proxy == "" {
		proxy = normalizeProxy(os.Getenv("HTTP_PROXY"))
	}
	runner.Proxy = proxy

	st.cfg = cfg
	st.runner = runner
	st.sc = sc
	st.repo = repo.New(cfg, runner)
	st.color = ui.ColorEnabled(cfg.UI.Color)
	return nil
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "version",
		Annotations: map[string]string{"skipInit": "true"},
		Short:       "显示 scoop-sp 版本",
		Run: func(cmd *cobra.Command, args []string) {
			if st.jsonOut {
				_ = ui.JSON(os.Stdout, map[string]string{"version": Version})
				return
			}
			fmt.Printf("scoop-sp %s\n", Version)
		},
	}
}
