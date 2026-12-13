// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package server

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbaccustom "github.com/ydcloud-dy/opshub/internal/service/rbac"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// UploadServer 上传服务
type UploadServer struct {
	db        *gorm.DB
	uploadDir string
	uploadURL string
}

// NewUploadServer 创建上传服务
func NewUploadServer(db *gorm.DB, uploadDir, uploadURL string) *UploadServer {
	// 确保上传目录存在
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		appLogger.Error("创建上传目录失败", zap.Error(err))
	}

	return &UploadServer{
		db:        db,
		uploadDir: uploadDir,
		uploadURL: uploadURL,
	}
}

// UploadAvatar 上传头像
// @Summary 上传用户头像
// @Description 上传用户头像图片，支持常见图片格式，最大2MB
// @Tags 文件上传
// @Accept multipart/form-data
// @Produce json
// @Security Bearer
// @Param file formData file true "头像图片文件"
// @Success 200 {object} map[string]interface{} "上传成功"
// @Failure 400 {object} map[string]interface{} "参数错误"
// @Failure 401 {object} map[string]interface{} "未登录"
// @Router /api/v1/upload/avatar [post]
func detectSafeRasterImage(r io.Reader, filename string, allowICO bool) (string, []byte, error) {
	head := make([]byte, 512)
	n, err := io.ReadFull(r, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", nil, err
	}
	if n == 0 {
		return "", nil, fmt.Errorf("empty file")
	}
	head = head[:n]
	origExt := strings.ToLower(filepath.Ext(filename))
	mimeType := http.DetectContentType(head)
	switch mimeType {
	case "image/png":
		if origExt != "" && origExt != ".png" {
			return "", nil, fmt.Errorf("extension mismatch")
		}
		return ".png", head, nil
	case "image/jpeg":
		if origExt == ".jpeg" {
			return ".jpeg", head, nil
		}
		if origExt != "" && origExt != ".jpg" {
			return "", nil, fmt.Errorf("extension mismatch")
		}
		return ".jpg", head, nil
	case "image/gif":
		if origExt != "" && origExt != ".gif" {
			return "", nil, fmt.Errorf("extension mismatch")
		}
		return ".gif", head, nil
	case "image/webp":
		if origExt != "" && origExt != ".webp" {
			return "", nil, fmt.Errorf("extension mismatch")
		}
		return ".webp", head, nil
	case "image/x-icon", "image/vnd.microsoft.icon":
		if allowICO && (origExt == "" || origExt == ".ico") {
			return ".ico", head, nil
		}
	}
	if allowICO && origExt == ".ico" && len(head) >= 4 && bytes.Equal(head[:4], []byte{0x00, 0x00, 0x01, 0x00}) {
		return ".ico", head, nil
	}
	return "", nil, fmt.Errorf("unsupported image type: %s", mimeType)
}

func (s *UploadServer) UploadAvatar(c *gin.Context) {
	const maxAvatarBytes = 2 * 1024 * 1024
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAvatarBytes+64*1024)

	// 获取上传的文件
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "获取文件失败或文件超过大小限制",
		})
		return
	}
	defer file.Close()

	// 验证文件大小 (2MB)
	if header.Size > maxAvatarBytes {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "图片大小不能超过 2MB",
		})
		return
	}

	ext, head, err := detectSafeRasterImage(file, header.Filename, false)
	if err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "仅支持真实 PNG/JPG/GIF/WebP 图片文件",
		})
		return
	}

	// 获取当前用户ID (从JWT中获取)
	userID := rbaccustom.GetUserID(c)
	if userID == 0 {
		c.JSON(401, gin.H{
			"code":    401,
			"message": "未登录",
		})
		return
	}

	// 生成唯一文件名
	filename := fmt.Sprintf("avatar_%d_%d%s", userID, time.Now().UnixNano(), ext)

	if err := os.MkdirAll(s.uploadDir, 0755); err != nil {
		appLogger.Error("创建目录失败", zap.Error(err))
		c.JSON(500, gin.H{"code": 500, "message": "保存文件失败"})
		return
	}

	// 保存文件
	dst := filepath.Join(s.uploadDir, filename)
	out, err := os.Create(dst)
	if err != nil {
		appLogger.Error("创建文件失败", zap.Error(err))
		c.JSON(500, gin.H{
			"code":    500,
			"message": "保存文件失败",
		})
		return
	}
	defer out.Close()

	written, err := io.Copy(out, io.LimitReader(io.MultiReader(bytes.NewReader(head), file), maxAvatarBytes+1))
	if err != nil || written > maxAvatarBytes {
		_ = out.Close()
		_ = os.Remove(dst)
		if written > maxAvatarBytes {
			c.JSON(400, gin.H{"code": 400, "message": "图片大小不能超过 2MB"})
			return
		}
		appLogger.Error("写入文件失败", zap.Error(err))
		c.JSON(500, gin.H{
			"code":    500,
			"message": "保存文件失败",
		})
		return
	}

	// 生成访问URL
	fileURL := fmt.Sprintf("%s/%s", s.uploadURL, filename)

	appLogger.Info("头像上传成功",
		zap.Uint("userID", userID),
		zap.String("filename", filename),
		zap.String("url", fileURL),
	)

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"url":  fileURL,
			"path": filename,
		},
	})
}

// UpdateUserAvatar 更新用户头像
// @Summary 更新用户头像地址
// @Description 更新当前用户的头像地址
// @Tags 文件上传
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body object true "头像地址" example({"avatar": "/uploads/avatar_1_1234567890.png"})
// @Success 200 {object} map[string]interface{} "更新成功"
// @Failure 400 {object} map[string]interface{} "参数错误"
// @Failure 401 {object} map[string]interface{} "未登录"
// @Router /api/v1/profile/avatar [put]
func (s *UploadServer) UpdateUserAvatar(c *gin.Context) {
	var req struct {
		Avatar string `json:"avatar" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "参数错误",
		})
		return
	}

	// 获取当前用户ID
	userID := rbaccustom.GetUserID(c)
	if userID == 0 {
		c.JSON(401, gin.H{
			"code":    401,
			"message": "未登录",
		})
		return
	}

	avatar := strings.TrimSpace(req.Avatar)
	if strings.Contains(avatar, "..") || !strings.HasPrefix(avatar, "/uploads/avatar_") {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "无效的头像路径",
		})
		return
	}
	switch strings.ToLower(filepath.Ext(avatar)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
	default:
		c.JSON(400, gin.H{
			"code":    400,
			"message": "不支持的头像文件格式",
		})
		return
	}
	req.Avatar = avatar

	// 更新用户头像
	if err := s.db.Model(&rbac.SysUser{}).Where("id = ?", userID).Update("avatar", req.Avatar).Error; err != nil {
		appLogger.Error("更新头像失败",
			zap.Uint("userID", userID),
			zap.Error(err),
		)
		c.JSON(500, gin.H{
			"code":    500,
			"message": "更新头像失败",
		})
		return
	}

	appLogger.Info("用户头像更新成功",
		zap.Uint("userID", userID),
		zap.String("avatar", req.Avatar),
	)

	c.JSON(200, gin.H{
		"code":    0,
		"message": "头像更新成功",
	})
}

// UploadPlugin 上传并安装插件
// @Summary 上传插件包
// @Description 上传并安装插件包，只支持 .zip 格式，最大50MB
// @Tags 插件管理
// @Accept multipart/form-data
// @Produce json
// @Security Bearer
// @Param file formData file true "插件zip包"
// @Success 200 {object} map[string]interface{} "安装成功"
// @Failure 400 {object} map[string]interface{} "参数错误"
// @Router /api/v1/plugins/upload [post]
func (s *UploadServer) UploadPlugin(c *gin.Context) {
	if !allowPluginSourceManagement(c) {
		return
	}
	// 获取上传的文件
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "获取文件失败",
		})
		return
	}
	defer file.Close()

	// 验证文件类型
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".zip") {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "只能上传 .zip 格式的插件包",
		})
		return
	}

	// 验证文件大小 (50MB)
	if header.Size > 50*1024*1024 {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "插件包大小不能超过 50MB",
		})
		return
	}

	// Use a private, unique file for each upload.
	out, err := os.CreateTemp("", "opshub-plugin-*.zip")
	if err != nil {
		appLogger.Error("创建临时文件失败", zap.Error(err))
		c.JSON(500, gin.H{
			"code":    500,
			"message": "保存文件失败",
		})
		return
	}

	zipPath := out.Name()
	defer os.Remove(zipPath)
	_, err = io.Copy(out, file)
	closeErr := out.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		appLogger.Error("写入文件失败", zap.Error(err))
		c.JSON(500, gin.H{"code": 500, "message": "保存文件失败"})
		return
	}

	// 获取项目根目录
	currentDir, err := os.Getwd()
	if err != nil {
		appLogger.Error("获取当前目录失败", zap.Error(err))
		c.JSON(500, gin.H{
			"code":    500,
			"message": "获取当前目录失败",
		})
		return
	}

	// 先检测插件名称（在解压之前）
	pluginName, err := s.detectPluginNameFromZip(zipPath)
	if err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "插件包必须只包含一个有效的插件"})
		return
	}

	// 解压插件
	if err := s.extractPlugin(zipPath, currentDir, pluginName); err != nil {
		appLogger.Error("解压插件失败", zap.Error(err))
		c.JSON(500, gin.H{
			"code":    500,
			"message": fmt.Sprintf("解压插件失败: %v", err),
		})
		return
	}

	// 自动注册插件（前后端导入和路由）
	if pluginName != "" {
		if err := s.registerPluginToFrontend(currentDir, pluginName); err != nil {
			appLogger.Warn("自动注册前端插件失败",
				zap.String("plugin", pluginName),
				zap.Error(err),
			)
			// 不中断，警告即可
		}

		if err := s.registerPluginToBackend(currentDir, pluginName); err != nil {
			appLogger.Warn("自动注册后端插件失败",
				zap.String("plugin", pluginName),
				zap.Error(err),
			)
			// 不中断，警告即可
		}
	}

	appLogger.Info("插件上传并安装成功",
		zap.String("filename", header.Filename),
		zap.String("pluginName", pluginName),
		zap.Int64("size", header.Size),
	)

	c.JSON(200, gin.H{
		"code":    0,
		"message": "插件安装成功，请重启服务使插件生效",
		"data": gin.H{
			"pluginName": pluginName,
		},
	})
}

var pluginSourceNamePattern = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")

func allowPluginSourceManagement(c *gin.Context) bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OPSHUB_PLUGIN_SOURCE_MANAGEMENT_ENABLED")), "true") {
		return true
	}
	c.JSON(403, gin.H{"code": 403, "message": "源码插件安装和卸载已禁用"})
	return false
}

func pluginArchivePath(name string) ([]string, error) {
	relative := strings.TrimSuffix(name, "/")
	if !fs.ValidPath(relative) || relative == "." || strings.ContainsAny(relative, `\:`) {
		return nil, fmt.Errorf("插件包路径无效")
	}
	return strings.Split(relative, "/"), nil
}

// detectPluginNameFromZip requires one backend plugin directory.
func (s *UploadServer) detectPluginNameFromZip(zipPath string) (string, error) {
	archive, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	var name string
	for _, file := range archive.File {
		if skipPluginArchiveEntry(file.Name) {
			continue
		}
		parts, err := pluginArchivePath(file.Name)
		if err != nil {
			return "", err
		}
		if len(parts) < 3 || parts[1] != "backend" {
			continue
		}
		if !pluginSourceNamePattern.MatchString(parts[2]) || (name != "" && name != parts[2]) {
			return "", fmt.Errorf("插件包必须只包含一个有效的插件")
		}
		name = parts[2]
	}
	if name == "" {
		return "", fmt.Errorf("未找到插件后端目录")
	}
	return name, nil
}

func skipPluginArchiveEntry(name string) bool {
	return strings.Contains(name, "__MACOSX") || strings.HasSuffix(name, "/.DS_Store")
}

// registerPluginToFrontend 自动添加前端插件导入
func (s *UploadServer) registerPluginToFrontend(currentDir, pluginName string) error {
	mainTsPath := filepath.Join(currentDir, "web", "src", "main.ts")

	// 读取文件
	content, err := os.ReadFile(mainTsPath)
	if err != nil {
		return fmt.Errorf("读取 main.ts 失败: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	importLine := fmt.Sprintf("import '@/plugins/%s'", pluginName)

	// 检查导入是否已存在
	for _, line := range lines {
		if strings.Contains(line, importLine) {
			appLogger.Info("前端插件导入已存在，跳过",
				zap.String("plugin", pluginName),
			)
			return nil
		}
	}

	// 找到最后一个现有的插件导入，或 @element-plus/icons-vue 导入
	var insertIdx int = -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "import '@/plugins/") || strings.Contains(lines[i], "import '@element-plus/icons-vue'") {
			insertIdx = i + 1
			break
		}
	}

	// 如果没找到，找第一个空行
	if insertIdx == -1 {
		for i, line := range lines {
			if strings.TrimSpace(line) == "" && i > 0 && strings.Contains(lines[i-1], "import") {
				insertIdx = i
				break
			}
		}
	}

	// 如果还是没找到，插到第14行之后（在 Element Plus 导入之后）
	if insertIdx == -1 {
		insertIdx = 14
	}

	// 在指定位置插入导入语句
	newLines := make([]string, 0, len(lines)+1)
	newLines = append(newLines, lines[:insertIdx]...)
	newLines = append(newLines, importLine)
	newLines = append(newLines, lines[insertIdx:]...)

	// 写回文件
	newContent := strings.Join(newLines, "\n")
	if err := os.WriteFile(mainTsPath, []byte(newContent), 0o644); err != nil {
		return fmt.Errorf("写入 main.ts 失败: %w", err)
	}

	appLogger.Info("前端插件导入添加成功",
		zap.String("plugin", pluginName),
		zap.String("line", importLine),
	)
	return nil
}

// registerPluginToBackend 自动添加后端插件导入和注册
func (s *UploadServer) registerPluginToBackend(currentDir, pluginName string) error {
	httpGoPath := filepath.Join(currentDir, "internal", "server", "http.go")

	// 读取文件
	content, err := os.ReadFile(httpGoPath)
	if err != nil {
		return fmt.Errorf("读取 http.go 失败: %w", err)
	}

	lines := strings.Split(string(content), "\n")

	// 生成导入和注册代码
	// 导入格式：{pluginName}plugin "github.com/ydcloud-dy/opshub/plugins/{pluginName}"
	// 注册格式：pluginMgr.Register({pluginName}plugin.New())
	pluginAlias := pluginName + "plugin"
	importStatement := fmt.Sprintf("\t%s \"github.com/ydcloud-dy/opshub/plugins/%s\"", pluginAlias, pluginName)

	// 检查导入和注册是否已存在
	importExists := false
	registrationExists := false
	for _, line := range lines {
		if strings.Contains(line, fmt.Sprintf("github.com/ydcloud-dy/opshub/plugins/%s", pluginName)) {
			importExists = true
		}
		if strings.Contains(line, fmt.Sprintf("%s.New()", pluginAlias)) {
			registrationExists = true
		}
	}

	if importExists && registrationExists {
		appLogger.Info("后端插件导入和注册已存在，跳过",
			zap.String("plugin", pluginName),
		)
		return nil
	}

	// 添加导入
	if !importExists {
		// 找到最后一个导入语句（在 import 块中）
		var importInsertIdx int = -1
		inImportBlock := false

		for i, line := range lines {
			if strings.Contains(line, "import (") {
				inImportBlock = true
			}
			if inImportBlock && strings.TrimSpace(line) == ")" {
				importInsertIdx = i
				break
			}
		}

		if importInsertIdx > -1 {
			lines = append(lines[:importInsertIdx], append([]string{importStatement}, lines[importInsertIdx:]...)...)
			appLogger.Info("后端插件导入添加成功",
				zap.String("plugin", pluginName),
				zap.String("line", importStatement),
			)
		}
	}

	// 添加注册
	if !registrationExists {
		// 找到最后一个完整的注册块（including closing }）
		var registrationInsertIdx int = -1

		// 从后往前找最后一个 pluginMgr.Register(
		lastRegisterIdx := -1
		for i := len(lines) - 1; i >= 0; i-- {
			if strings.Contains(lines[i], "pluginMgr.Register(") {
				lastRegisterIdx = i
				break
			}
		}

		if lastRegisterIdx > -1 {
			// 找到这个注册块的闭合 }
			braceCount := 0
			foundOpening := false
			blockEndIdx := lastRegisterIdx

			for blockEndIdx < len(lines) {
				line := lines[blockEndIdx]
				if strings.Contains(line, "{") {
					foundOpening = true
					braceCount++
				}
				if strings.Contains(line, "}") {
					braceCount--
					if foundOpening && braceCount == 0 {
						// 找到了闭合的 }
						registrationInsertIdx = blockEndIdx + 1
						break
					}
				}
				blockEndIdx++
			}
		}

		if registrationInsertIdx > -1 {
			// 生成完整的注册块
			fullRegistration := []string{
				"",
				fmt.Sprintf("\t// 注册 %s 插件", pluginName),
				fmt.Sprintf("\tif err := pluginMgr.Register(%s.New()); err != nil {", pluginAlias),
				fmt.Sprintf("\t\tappLogger.Error(\"注册%s插件失败\", zap.Error(err))", pluginName),
				"\t}",
			}

			// 直接将所有行一次性插入
			lines = append(lines[:registrationInsertIdx], append(fullRegistration, lines[registrationInsertIdx:]...)...)

			appLogger.Info("后端插件注册添加成功",
				zap.String("plugin", pluginName),
				zap.String("pluginAlias", pluginAlias),
			)
		}
	}

	// 写回文件
	newContent := strings.Join(lines, "\n")
	if err := os.WriteFile(httpGoPath, []byte(newContent), 0o644); err != nil {
		return fmt.Errorf("写入 http.go 失败: %w", err)
	}

	return nil
}

// extractPlugin only installs entries inside the two named plugin directories.
func (s *UploadServer) extractPlugin(zipPath, projectDir, pluginName string) error {
	archive, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer archive.Close()

	targets := make(map[*zip.File]string, len(archive.File))
	var total uint64
	for _, file := range archive.File {
		if skipPluginArchiveEntry(file.Name) {
			continue
		}
		target, err := pluginArchiveTarget(file, pluginName)
		if err != nil {
			return err
		}
		if target == "" {
			continue
		}
		if file.UncompressedSize64 > (250<<20)-total {
			return fmt.Errorf("插件包展开大小超过限制")
		}
		total += file.UncompressedSize64
		targets[file] = target
	}
	project, err := os.OpenRoot(projectDir)
	if err != nil {
		return err
	}
	defer project.Close()
	for _, file := range archive.File {
		target := targets[file]
		if target == "" {
			continue
		}
		if file.FileInfo().IsDir() {
			if err := ensurePluginDirectories(project, target); err != nil {
				return err
			}
			continue
		}
		if err := ensurePluginDirectories(project, filepath.Dir(target)); err != nil {
			return err
		}
		if err := s.extractFile(file, project, target); err != nil {
			return fmt.Errorf("提取插件文件失败: %w", err)
		}
	}
	return nil
}

func pluginArchiveTarget(file *zip.File, pluginName string) (string, error) {
	parts, err := pluginArchivePath(file.Name)
	if err != nil {
		return "", err
	}
	info := file.FileInfo()
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", fmt.Errorf("插件包仅支持普通文件及目录")
	}
	if len(parts) == 1 && info.IsDir() {
		return "", nil
	}
	if len(parts) < 2 {
		return "", fmt.Errorf("插件包目录结构无效")
	}
	relative := strings.Join(parts[1:], "/")
	for _, prefix := range []string{"backend", "web/src/plugins"} {
		base := prefix + "/" + pluginName
		if relative == base || strings.HasPrefix(relative, base+"/") {
			if relative == base && !info.IsDir() {
				return "", fmt.Errorf("插件根路径必须是目录")
			}
			if prefix == "backend" {
				relative = "plugins/" + strings.TrimPrefix(relative, "backend/")
			}
			return filepath.FromSlash(relative), nil
		}
		if info.IsDir() && strings.HasPrefix(base, relative+"/") {
			return "", nil
		}
	}
	return "", fmt.Errorf("插件包文件超出插件目录")
}

// Reject pre-existing symbolic links in the installation path too.
func ensurePluginDirectories(root *os.Root, name string) error {
	var directory string
	for _, element := range strings.Split(name, string(filepath.Separator)) {
		directory = filepath.Join(directory, element)
		info, err := root.Lstat(directory)
		if os.IsNotExist(err) {
			if err := root.Mkdir(directory, 0755); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("插件目录不可用")
		}
	}
	return nil
}

// removePluginImportFromFrontend 从前端 main.ts 中删除插件导入
func (s *UploadServer) removePluginImportFromFrontend(currentDir, pluginName string) error {
	mainTsPath := filepath.Join(currentDir, "web", "src", "main.ts")

	// 读取文件
	content, err := os.ReadFile(mainTsPath)
	if err != nil {
		appLogger.Warn("读取 main.ts 失败，可能已被删除",
			zap.String("plugin", pluginName),
			zap.String("path", mainTsPath),
			zap.Error(err),
		)
		return nil // 不作为错误处理
	}

	lines := strings.Split(string(content), "\n")
	var filteredLines []string
	removed := false

	// 删除对应的 import 行
	for _, line := range lines {
		// 查找 import '@/plugins/{pluginName}' 的行
		importPattern := fmt.Sprintf("import '@/plugins/%s'", pluginName)
		if strings.Contains(line, importPattern) {
			removed = true
			appLogger.Info("移除前端插件导入",
				zap.String("plugin", pluginName),
				zap.String("line", strings.TrimSpace(line)),
			)
			continue // 跳过这一行
		}
		filteredLines = append(filteredLines, line)
	}

	if !removed {
		appLogger.Warn("未在 main.ts 中找到插件导入",
			zap.String("plugin", pluginName),
		)
		return nil
	}

	// 写回文件
	newContent := strings.Join(filteredLines, "\n")
	if err := os.WriteFile(mainTsPath, []byte(newContent), 0o644); err != nil {
		appLogger.Error("写入 main.ts 失败",
			zap.String("plugin", pluginName),
			zap.Error(err),
		)
		return fmt.Errorf("写入 main.ts 失败: %w", err)
	}

	appLogger.Info("前端插件导入删除成功",
		zap.String("plugin", pluginName),
	)
	return nil
}

// removePluginImportFromBackend 从后端 http.go 中删除插件导入
func (s *UploadServer) removePluginImportFromBackend(currentDir, pluginName string) error {
	httpGoPath := filepath.Join(currentDir, "internal", "server", "http.go")

	// 读取文件
	content, err := os.ReadFile(httpGoPath)
	if err != nil {
		appLogger.Warn("读取 http.go 失败",
			zap.String("plugin", pluginName),
			zap.String("path", httpGoPath),
			zap.Error(err),
		)
		return nil
	}

	lines := strings.Split(string(content), "\n")
	var filteredLines []string
	importRemoved := false
	registrationRemoved := false
	i := 0

	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		// 检查是否是导入行：例如 k8splugin "github.com/ydcloud-dy/opshub/plugins/kubernetes"
		importPattern := fmt.Sprintf("github.com/ydcloud-dy/opshub/plugins/%s", pluginName)
		if strings.Contains(line, importPattern) && strings.Contains(line, "\"") {
			importRemoved = true
			appLogger.Info("移除后端插件导入",
				zap.String("plugin", pluginName),
				zap.String("line", trimmed),
			)
			i++
			continue
		}

		// 检查是否是注册块的开始（包含注释行 // 注册 xxx 插件 或 if err := pluginMgr.Register()）
		pluginAlias := pluginName + "plugin"
		isRegistrationStart := strings.Contains(trimmed, fmt.Sprintf("// 注册 %s 插件", pluginName)) ||
			strings.Contains(trimmed, fmt.Sprintf("if err := pluginMgr.Register(%s.New())", pluginAlias))

		if isRegistrationStart {
			// 找到这个注册块的开始
			blockStart := i

			// 如果这一行是注释，下一行应该是 if 语句
			if strings.Contains(trimmed, "//") {
				i++
				if i < len(lines) {
					// 跳过 if 语句行
					blockStart = i
				}
			}

			// 现在 i 应该指向 if 语句
			// 找到这个块的末尾（找到闭合的 }）
			blockEnd := i
			braceCount := 0
			foundOpening := false

			for blockEnd < len(lines) {
				blockLine := lines[blockEnd]
				blockTrimmed := strings.TrimSpace(blockLine)

				if strings.Contains(blockTrimmed, "{") {
					foundOpening = true
					braceCount++
				}
				if strings.Contains(blockTrimmed, "}") {
					braceCount--
					if foundOpening && braceCount == 0 {
						// 找到了闭合的 }
						break
					}
				}
				blockEnd++
			}

			// 删除从注释行（如果有）到闭合 } 的所有行
			deleteStart := blockStart
			if blockStart > 0 && strings.Contains(strings.TrimSpace(lines[blockStart-1]), fmt.Sprintf("// 注册 %s 插件", pluginName)) {
				deleteStart = blockStart - 1
			}

			// 跳过删除的行，加上一个空行
			i = blockEnd + 1
			if i < len(lines) && strings.TrimSpace(lines[i]) == "" {
				i++ // 跳过空行
			}

			registrationRemoved = true
			appLogger.Info("移除后端插件注册块",
				zap.String("plugin", pluginName),
				zap.Int("startLine", deleteStart),
				zap.Int("endLine", blockEnd),
			)
			continue
		}

		filteredLines = append(filteredLines, line)
		i++
	}

	if !importRemoved && !registrationRemoved {
		appLogger.Warn("未在 http.go 中找到插件导入和注册",
			zap.String("plugin", pluginName),
		)
		return nil
	}

	// 写回文件
	newContent := strings.Join(filteredLines, "\n")
	if err := os.WriteFile(httpGoPath, []byte(newContent), 0o644); err != nil {
		appLogger.Error("写入 http.go 失败",
			zap.String("plugin", pluginName),
			zap.Error(err),
		)
		return fmt.Errorf("写入 http.go 失败: %w", err)
	}

	appLogger.Info("后端插件导入和注册删除成功",
		zap.String("plugin", pluginName),
		zap.Bool("import_removed", importRemoved),
		zap.Bool("registration_removed", registrationRemoved),
	)
	return nil
}

// UninstallPlugin 卸载插件
// @Summary 卸载插件
// @Description 卸载指定的插件，删除相关文件和配置
// @Tags 插件管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param name path string true "插件名称"
// @Success 200 {object} map[string]interface{} "卸载成功"
// @Failure 400 {object} map[string]interface{} "参数错误"
// @Router /api/v1/plugins/{name}/uninstall [delete]
func (s *UploadServer) UninstallPlugin(c *gin.Context) {
	if !allowPluginSourceManagement(c) {
		return
	}
	pluginName := c.Param("name")
	if !pluginSourceNamePattern.MatchString(pluginName) {
		c.JSON(400, gin.H{
			"code":    400,
			"message": "插件名称无效",
		})
		return
	}

	// 获取项目根目录
	currentDir, err := os.Getwd()
	if err != nil {
		appLogger.Error("获取当前目录失败", zap.Error(err))
		c.JSON(500, gin.H{
			"code":    500,
			"message": "获取当前目录失败",
		})
		return
	}

	// 第一步：删除前端插件导入（从 main.ts）
	if err := s.removePluginImportFromFrontend(currentDir, pluginName); err != nil {
		appLogger.Warn("删除前端插件导入失败，继续执行",
			zap.String("plugin", pluginName),
			zap.Error(err),
		)
		// 继续执行，不中断
	}

	// 第二步：删除后端插件导入和注册（从 http.go）
	if err := s.removePluginImportFromBackend(currentDir, pluginName); err != nil {
		appLogger.Warn("删除后端插件导入失败，继续执行",
			zap.String("plugin", pluginName),
			zap.Error(err),
		)
		// 继续执行，不中断
	}

	// 第三步：删除前端插件目录
	webPluginDir := filepath.Join(currentDir, "web", "src", "plugins", pluginName)
	if err := os.RemoveAll(webPluginDir); err != nil {
		appLogger.Error("删除前端插件目录失败",
			zap.String("plugin", pluginName),
			zap.String("path", webPluginDir),
			zap.Error(err),
		)
		// 继续执行，不中断
	} else {
		appLogger.Info("前端插件目录删除成功",
			zap.String("plugin", pluginName),
			zap.String("path", webPluginDir),
		)
	}

	// 第四步：删除后端插件目录
	backendPluginDir := filepath.Join(currentDir, "plugins", pluginName)
	if err := os.RemoveAll(backendPluginDir); err != nil {
		appLogger.Error("删除后端插件目录失败",
			zap.String("plugin", pluginName),
			zap.String("path", backendPluginDir),
			zap.Error(err),
		)
		// 继续执行，不中断
	} else {
		appLogger.Info("后端插件目录删除成功",
			zap.String("plugin", pluginName),
			zap.String("path", backendPluginDir),
		)
	}

	// 第五步：从数据库中删除插件状态
	if err := s.db.Exec("DELETE FROM plugin_states WHERE name = ?", pluginName).Error; err != nil {
		appLogger.Error("删除插件状态失败",
			zap.String("plugin", pluginName),
			zap.Error(err),
		)
	} else {
		appLogger.Info("插件状态删除成功", zap.String("plugin", pluginName))
	}

	appLogger.Info("插件卸载成功", zap.String("plugin", pluginName))

	c.JSON(200, gin.H{
		"code":    0,
		"message": "插件卸载成功，请刷新页面并重启服务以生效",
	})
}

// extractFile 提取单个文件
func (s *UploadServer) extractFile(f *zip.File, root *os.Root, targetPath string) error {
	// 打开zip中的文件
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	// 创建目标文件
	if info, err := root.Lstat(targetPath); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("插件安装目标不是普通文件")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	outFile, err := root.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer outFile.Close()

	// 复制内容
	_, err = io.Copy(outFile, rc)
	return err
}
