package server

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/ydcloud-dy/opshub/cmd/root"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/internal/data"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	monitormodel "github.com/ydcloud-dy/opshub/plugins/monitor/model"
	sslmodel "github.com/ydcloud-dy/opshub/plugins/ssl-cert/model"
	"gorm.io/gorm"
)

func init() {
	var apply, restorePlaintext bool
	cmd := &cobra.Command{
		Use:   "resource-secrets",
		Short: "检查或转换证书私钥、DNS 配置和告警通道的存储格式",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := conf.Load(root.GetConfigFile())
			if err != nil {
				return errors.New("无法读取资源密文迁移配置")
			}
			db, err := data.NewData(cfg)
			if err != nil {
				return errors.New("无法连接资源密文迁移数据库")
			}
			defer db.Close()

			results, err := assetdata.ConvertGovernanceSecrets(cmd.Context(), db.DB(), restorePlaintext, apply)
			if err != nil {
				return err
			}
			status := "待转换"
			if apply {
				status = "已转换"
			}
			for _, result := range results {
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s.%s %d\n", status, result.Table, result.Column, result.Changes)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "写入数据库，默认仅预览计数")
	cmd.Flags().BoolVar(&restorePlaintext, "restore-plaintext", false, "恢复旧版存储格式，应用前必须停止后端写入")
	root.Cmd.AddCommand(cmd)
}

// Existing disabled plugins may have stored rows, but their Enable method
// will not migrate the table on startup. Widen only known secret columns.
func migratePluginResourceSecretColumns(db *gorm.DB) error {
	for _, field := range []struct {
		model  any
		column string
	}{
		{&sslmodel.SSLCertificate{}, "private_key"},
		{&sslmodel.DNSProvider{}, "config"},
		{&monitormodel.AlertChannel{}, "config"},
	} {
		if !db.Migrator().HasTable(field.model) {
			continue
		}
		columns, err := db.Migrator().ColumnTypes(field.model)
		if err != nil {
			return err
		}
		for _, column := range columns {
			if column.Name() == field.column && !strings.EqualFold(column.DatabaseTypeName(), "LONGTEXT") {
				if err := db.Migrator().AlterColumn(field.model, field.column); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}
