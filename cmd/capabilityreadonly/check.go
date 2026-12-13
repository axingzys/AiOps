package capabilityreadonly

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/ydcloud-dy/opshub/cmd/root"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func init() {
	command := &cobra.Command{Use: "capability-readonly", Short: "检查集群专用只读执行器部署"}
	var registry string
	var probe bool
	var requireLoki bool
	var clusterIDs []string
	check := &cobra.Command{
		Use: "check", Short: "校验注册表、凭据及可选的 Loki 连通性", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := registry
			if path == "" {
				path = os.Getenv(service.CapabilityReadOnlyExecutorConfigPathEnv)
			}
			if path == "" {
				return fmt.Errorf("请设置 %s 或 --registry", service.CapabilityReadOnlyExecutorConfigPathEnv)
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			ids := make([]uint64, 0, len(clusterIDs))
			for _, value := range clusterIDs {
				id, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
				if err != nil || id == 0 {
					return fmt.Errorf("--cluster-ids 必须是以逗号分隔的正整数集群 ID")
				}
				ids = append(ids, id)
			}
			count, err := service.CheckCapabilityReadOnlyExecutors(ctx, path, probe, requireLoki, ids...)
			if err != nil {
				return err
			}
			if len(ids) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), "Only registered clusters were checked; use --cluster-ids to detect missing clusters.")
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "read-only executor check passed: %d cluster(s), probe=%t\n", count, probe)
			return err
		},
	}
	check.Flags().StringVar(&registry, "registry", "", "执行器注册表绝对路径")
	check.Flags().BoolVar(&probe, "probe", false, "使用专用身份验证集群 UID 和 Loki ready/labels 接口")
	check.Flags().BoolVar(&requireLoki, "require-loki", false, "要求指定集群各自配置 Loki Service 白名单；未指定集群时要求至少一项")
	check.Flags().StringSliceVar(&clusterIDs, "cluster-ids", nil, "必须配置的集群 ID，例如 1,2；可重复指定")
	command.AddCommand(check)
	root.Cmd.AddCommand(command)
}
