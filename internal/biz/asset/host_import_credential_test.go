package asset

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/internal/conf"
)

type importHostRepo struct {
	HostRepo
	created []*Host
}

func (r *importHostRepo) Create(_ context.Context, host *Host) error {
	r.created = append(r.created, host)
	return nil
}

func (r *importHostRepo) CreateOrUpdate(_ context.Context, host *Host) error {
	r.created = append(r.created, host)
	return nil
}

func (r *importHostRepo) Update(context.Context, *Host) error { return nil }
func (r *importHostRepo) Delete(context.Context, uint) error  { return nil }
func (r *importHostRepo) GetByID(context.Context, uint) (*Host, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *importHostRepo) List(context.Context, HostListQuery) ([]*Host, int64, error) {
	return nil, 0, nil
}
func (r *importHostRepo) MachineTypeFacets(context.Context, HostListQuery) (*HostMachineTypeFacets, error) {
	return &HostMachineTypeFacets{}, nil
}
func (r *importHostRepo) GetByGroupID(context.Context, uint) ([]*Host, error) { return nil, nil }
func (r *importHostRepo) GetByIP(context.Context, string) (*Host, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *importHostRepo) GetByCloudInstanceID(context.Context, string) (*Host, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *importHostRepo) CountByCredentialID(context.Context, uint) (int64, error) {
	return 0, nil
}

type importGroupRepo struct {
	groups []*AssetGroup
}

func (*importGroupRepo) Create(context.Context, *AssetGroup) error { return nil }
func (*importGroupRepo) Update(context.Context, *AssetGroup) error { return nil }
func (*importGroupRepo) Delete(context.Context, uint) error        { return nil }
func (*importGroupRepo) GetByID(context.Context, uint) (*AssetGroup, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *importGroupRepo) GetAll(context.Context) ([]*AssetGroup, error) { return r.groups, nil }
func (*importGroupRepo) CountHostsByGroup(context.Context, []uint) (map[uint]int, error) {
	return nil, nil
}
func (*importGroupRepo) List(context.Context, int, int, string) ([]*AssetGroup, int64, error) {
	return nil, 0, nil
}
func TestImportFromExcelChecksAllDestinationGroupsBeforeWrites(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	rows := [][]any{
		{"主机名称", "分组编码", "SSH用户名", "IP地址"},
		{"allowed", "", "root", "192.0.2.10"},
		{"denied", "restricted", "root", "192.0.2.11"},
	}
	for i, cell := range []string{"A1", "A2", "A3"} {
		if err := f.SetSheetRow(sheet, cell, &rows[i]); err != nil {
			t.Fatal(err)
		}
	}
	workbook, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}

	hostRepo := &importHostRepo{}
	groupRepo := &importGroupRepo{groups: []*AssetGroup{{Model: gorm.Model{ID: 6}, Code: "restricted"}}}
	credentialRepo := &credentialCenterRepoStub{credential: &Credential{ID: 1, Name: "unused"}}
	uc := NewHostUseCase(hostRepo, credentialRepo, groupRepo, nil, nil, nil, conf.PrometheusConfig{}, nil)
	denied := errors.New("group denied")
	var checked []uint
	result, err := uc.ImportFromExcelWithAuthorization(context.Background(), workbook.Bytes(), HostSourceTypeSelf, HostMachineTypeUnknown, 5, func(groupID uint) error {
		checked = append(checked, groupID)
		if groupID != 5 {
			return denied
		}
		return nil
	})
	if !errors.Is(err, denied) || result != nil || len(hostRepo.created) != 0 {
		t.Fatalf("result = %#v, error = %v, writes = %d", result, err, len(hostRepo.created))
	}
	if len(checked) != 2 || checked[0] != 5 || checked[1] != 6 {
		t.Fatalf("checked groups = %v, want [5 6]", checked)
	}
}

func TestHostConnectionChangeRevalidatesExistingCredential(t *testing.T) {
	winRMPort, winRMID := 5985, uint(1)
	oldSSH := Host{IP: "192.0.2.10", Port: 22, OSType: OSTypeLinux, ManagementMode: ManagementModeSSH, CredentialID: 1, CollectionModeExplicit: true}
	oldLegacySSH := Host{IP: "192.0.2.10", Port: 22, OSType: OSTypeLinux, ManagementMode: ManagementModeAgent, CredentialID: 1}
	oldWinRM := Host{IP: "192.0.2.10", OSType: OSTypeWindows, ManagementMode: ManagementModeWinRM, WinRMPort: &winRMPort, WinRMCredentialID: &winRMID, CollectionModeExplicit: true}
	oldDesktop := Host{IP: "192.0.2.10", OSType: OSTypeWindows, ManagementMode: ManagementModeAgent, DesktopPort: 3389, DesktopProtocol: "rdp", DesktopCredentialID: 1}
	uc := &HostUseCase{credentialRepo: &credentialCenterRepoStub{credential: &Credential{ID: 1, Status: CredentialStatusDisabled}}}
	for _, tc := range []struct {
		name   string
		old    Host
		change func(*Host)
		want   string
	}{
		{"ssh address", oldSSH, func(h *Host) { h.IP = "192.0.2.11" }, "SSH 凭据不可用"},
		{"ssh port", oldSSH, func(h *Host) { h.Port = 2222 }, "SSH 凭据不可用"},
		{"legacy ssh port", oldLegacySSH, func(h *Host) { h.Port = 2222 }, "管理凭据不可用"},
		{"winrm port", oldWinRM, func(h *Host) { port := 5986; h.WinRMPort = &port }, "WINRM 凭据不可用"},
		{"desktop port", oldDesktop, func(h *Host) { h.DesktopPort = 3390 }, "桌面凭据不可用"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newHost := tc.old
			if err := uc.validateCredentialBindings(context.Background(), &newHost, &tc.old); err != nil {
				t.Fatalf("unchanged connection rejected: %v", err)
			}
			tc.change(&newHost)
			err := uc.validateCredentialBindings(context.Background(), &newHost, &tc.old)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "停用") {
				t.Fatalf("changed connection error = %v, want disabled %q", err, tc.want)
			}
		})
	}
}

func TestImportFromExcelWithTypeValidatesNewCredentialBinding(t *testing.T) {
	tests := []struct {
		name        string
		credential  *Credential
		wantSuccess int
		wantError   string
	}{
		{
			name: "enabled compatible host credential",
			credential: &Credential{
				ID: 1, Name: "import-credential", Category: CredentialCategoryHost,
				TargetType: "linux", Protocol: "ssh", Type: "password",
				AuthMethod: CredentialAuthPassword, Status: CredentialStatusEnabled,
			},
			wantSuccess: 1,
		},
		{
			name: "disabled credential",
			credential: &Credential{
				ID: 2, Name: "import-credential", Category: CredentialCategoryHost,
				TargetType: "linux", Protocol: "ssh", Type: "password",
				AuthMethod: CredentialAuthPassword, Status: CredentialStatusDisabled,
			},
			wantError: "停用",
		},
		{
			name: "incompatible database credential",
			credential: &Credential{
				ID: 3, Name: "import-credential", Category: CredentialCategoryDatabase,
				TargetType: "mysql", Protocol: "ssh", Type: "password",
				AuthMethod: CredentialAuthDBPassword, Status: CredentialStatusEnabled,
			},
			wantError: "不兼容",
		},
	}

	excelData := importHostWorkbook(t, "import-credential")
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hostRepo := &importHostRepo{}
			credentialRepo := &credentialCenterRepoStub{credential: test.credential}
			uc := NewHostUseCase(hostRepo, credentialRepo, &importGroupRepo{}, nil, nil, nil, conf.PrometheusConfig{}, nil)

			result, err := uc.ImportFromExcelWithType(context.Background(), excelData, HostSourceTypeSelf, HostMachineTypeUnknown, 0)
			if err != nil {
				t.Fatalf("ImportFromExcelWithType() error = %v", err)
			}
			if result.SuccessCount != test.wantSuccess {
				t.Fatalf("success count = %d, want %d; errors = %v", result.SuccessCount, test.wantSuccess, result.Errors)
			}
			if test.wantError == "" {
				if len(hostRepo.created) != 1 {
					t.Fatalf("created hosts = %d, want 1", len(hostRepo.created))
				}
				if hostRepo.created[0].ManagementCredentialID != test.credential.ID {
					t.Fatalf("management credential = %d, want %d", hostRepo.created[0].ManagementCredentialID, test.credential.ID)
				}
				return
			}
			if len(hostRepo.created) != 0 {
				t.Fatalf("invalid credential created %d hosts", len(hostRepo.created))
			}
			if result.FailedCount != 1 || len(result.Errors) != 1 || !strings.Contains(result.Errors[0], test.wantError) {
				t.Fatalf("failed result = %#v, want error containing %q", result, test.wantError)
			}
		})
	}
}

func importHostWorkbook(t *testing.T, credentialName string) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	if err := f.SetSheetRow(sheet, "A1", &[]any{"主机名称", "分组编码", "SSH用户名", "IP地址", "SSH端口", "凭证名称"}); err != nil {
		t.Fatalf("write workbook header: %v", err)
	}
	if err := f.SetSheetRow(sheet, "A2", &[]any{"imported-host", "", "root", "192.0.2.10", 22, credentialName}); err != nil {
		t.Fatalf("write workbook row: %v", err)
	}
	buffer, err := f.WriteToBuffer()
	if err != nil {
		t.Fatalf("serialize workbook: %v", err)
	}
	return buffer.Bytes()
}
