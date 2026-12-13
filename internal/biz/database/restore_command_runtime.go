package database

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
)

type restoreCommandSpec struct {
	Commands     []string
	Args         []string
	Env          []string
	DatabaseName string
	InputMode    string
	Runner       func(ctx context.Context, inputPath string) error
	PreRun       func(ctx context.Context) error
}

const (
	restoreInputModeGzip = "gzip"
	restoreInputModeRaw  = "raw"
)

func resolveRestoreDatabaseName(item *DatabaseInstance, credential *ConnectionCredential) (string, error) {
	return resolveBackupDatabaseName(item, credential)
}

func buildRestoreCommandSpec(item *DatabaseInstance, credential *ConnectionCredential, databaseName, backupType, restoreStrategy string) (*restoreCommandSpec, error) {
	if item == nil {
		return nil, fmt.Errorf("目标数据库实例不存在")
	}
	if strings.TrimSpace(databaseName) == "" {
		return nil, fmt.Errorf("恢复目标数据库不能为空")
	}
	backupType = normalizeBackupType(backupType)
	restoreStrategy = normalizeRestoreStrategy(restoreStrategy)
	switch normalizeDBType(item.DBType) {
	case DBTypeMySQL, DBTypeMariaDB:
		return &restoreCommandSpec{
			DatabaseName: databaseName,
			Runner: func(ctx context.Context, inputPath string) error {
				return runMySQLLogicalRestore(ctx, item, credential, databaseName, inputPath, restoreStrategy)
			},
		}, nil
	case DBTypePostgreSQL:
		if credential == nil || strings.TrimSpace(credential.Username) == "" {
			return nil, fmt.Errorf("凭据用户名不能为空")
		}
		if credential.Password == "" {
			return nil, fmt.Errorf("凭据密码不能为空")
		}
		host := strings.TrimSpace(item.Host)
		port := fmt.Sprintf("%d", item.Port)
		username := strings.TrimSpace(credential.Username)
		sslMode := "disable"
		if item.TLSEnabled {
			sslMode = "require"
		}
		env := []string{"PGPASSWORD=" + credential.Password, "PGSSLMODE=" + sslMode}
		if backupType == DatabaseBackupTypeLogicalCustom {
			spec := &restoreCommandSpec{
				Commands: []string{"pg_restore"},
				Args: []string{
					"--host", host,
					"--port", port,
					"--username", username,
					"--dbname", databaseName,
					"--no-owner",
					"--no-privileges",
				},
				Env:          env,
				DatabaseName: databaseName,
				InputMode:    restoreInputModeRaw,
			}
			if restoreStrategy == DatabaseRestoreStrategyDatabaseClean {
				spec.PreRun = func(ctx context.Context) error { return cleanPostgreSQLDatabase(ctx, item, credential, databaseName) }
			}
			return spec, nil
		}
		spec := &restoreCommandSpec{
			Commands: []string{"psql"},
			Args: []string{
				"--host", host,
				"--port", port,
				"--username", username,
				"--dbname", databaseName,
				"--set", "ON_ERROR_STOP=1",
			},
			Env:          env,
			DatabaseName: databaseName,
			InputMode:    restoreInputModeGzip,
		}
		if restoreStrategy == DatabaseRestoreStrategyDatabaseClean {
			spec.PreRun = func(ctx context.Context) error { return cleanPostgreSQLDatabase(ctx, item, credential, databaseName) }
		}
		return spec, nil
	case DBTypeRedis:
		return buildRedisRestoreCommandSpec(item, credential, databaseName)
	default:
		return nil, fmt.Errorf("%s 恢复演练将在后续批次接入", DBTypeText(item.DBType))
	}
}

func runRestoreCommand(ctx context.Context, spec *restoreCommandSpec, inputPath string) error {
	if spec == nil {
		return fmt.Errorf("恢复命令不能为空")
	}
	if spec.Runner != nil {
		if spec.PreRun != nil {
			if err := spec.PreRun(ctx); err != nil {
				return err
			}
		}
		return spec.Runner(ctx, inputPath)
	}
	commandPath, err := findBackupCommand(spec.Commands)
	if err != nil {
		return err
	}
	input, err := os.Open(inputPath)
	if err != nil {
		return fmt.Errorf("打开恢复文件失败: %w", err)
	}
	defer input.Close()
	var reader io.Reader = input
	inputMode := strings.ToLower(strings.TrimSpace(spec.InputMode))
	if inputMode == "" {
		inputMode = restoreInputModeGzip
	}
	var gzipReader *gzip.Reader
	if inputMode == restoreInputModeGzip {
		gzipReader, err = gzip.NewReader(input)
		if err != nil {
			return fmt.Errorf("打开恢复压缩文件失败: %w", err)
		}
		defer gzipReader.Close()
		reader = gzipReader
	}
	var stderr bytes.Buffer
	cmd := backupCommandFactory(ctx, commandPath, spec.Args...)
	cmd.Env = append(os.Environ(), spec.Env...)
	cmd.Stdin = reader
	cmd.Stderr = &stderr
	if spec.PreRun != nil {
		if err := spec.PreRun(ctx); err != nil {
			return err
		}
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("执行恢复命令失败: %s", trimBackupCommandError(stderr.String(), err))
	}
	return nil
}
