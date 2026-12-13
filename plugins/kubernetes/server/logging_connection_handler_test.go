package server

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoggingConnectionRejectsUnsafeConfiguration(t *testing.T) {
	good := `{"dataScope":{"mode":"dedicated"},"endpoint":{"type":"cluster_service","namespace":"log","serviceName":"loki","servicePort":3100,"scheme":"http"}}`
	cases := []struct {
		body  string
		valid bool
	}{
		{good, true}, {strings.Replace(good, "cluster_service", "external_url", 1), false},
		{strings.Replace(good, `"scheme":"http"`, `"scheme":"http","url":"http://169.254.169.254"`, 1), false},
		{strings.TrimSuffix(good, "}") + `,"tenant":{"headerName":"Authorization","defaultTenant":"secret"}}`, false},
		{good + `{}`, false}, {strings.TrimSuffix(good, "}") + `,"token":"secret"}`, false},
	}
	for _, tc := range cases {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		_, err := decodeLoggingConnection(c)
		if (err == nil) != tc.valid {
			t.Fatalf("valid=%v err=%v", tc.valid, err)
		}
	}
}

func TestLoggingConnectionViewerCannotTestOrSave(t *testing.T) {
	for _, save := range []bool{false, true} {
		sqlDB, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		mock.ExpectQuery("SELECT .*sys_role").WithArgs(uint(77)).WillReturnRows(sqlmock.NewRows([]string{"id", "code"}).AddRow(1, "k8s-viewer"))
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("user_id", uint(77))
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`))
		(&AddonHandler{db: db}).configureLoggingConnection(c, save)
		if w.Code != 403 {
			t.Fatalf("save=%v status=%d", save, w.Code)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
		sqlDB.Close()
	}
}
