package service

import (
	"reflect"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestSelectEmailReceiversDirectOverridesDBReceivers(t *testing.T) {
	receivers := []model.AlertReceiver{
		{Email: "db@example.com", EnableEmail: true},
	}

	got := selectEmailReceivers(receivers, []string{"ops@example.com"})
	want := []string{"ops@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selectEmailReceivers() = %#v, want %#v", got, want)
	}
}

func TestSelectEmailReceiversFallsBackToDBReceivers(t *testing.T) {
	receivers := []model.AlertReceiver{
		{Email: "db@example.com", EnableEmail: true},
	}

	got := selectEmailReceivers(receivers, nil)
	want := []string{"db@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selectEmailReceivers() = %#v, want %#v", got, want)
	}
}
