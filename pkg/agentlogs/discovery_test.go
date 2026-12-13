package agentlogs

import "testing"

func TestNormalizeDiscoveryPaths(t *testing.T) {
	for _, subdir := range []string{"logs", "package/logs"} {
		request := DiscoveryRequest{Root: "/srv/workspace///", ServicePattern: "twms-*", LogSubdir: subdir}
		got, err := NormalizeDiscovery(request)
		if err != nil || got.Root != "/srv/workspace" || got.LogSubdir != subdir || got.ServicePattern != request.ServicePattern {
			t.Fatalf("unexpected normalization for %q: %+v, %v", subdir, got, err)
		}
	}
	for _, subdir := range []string{"/package/logs", "../logs", "package/../logs", "package//logs", "package/logs/", `package\logs`} {
		request := DiscoveryRequest{Root: "/srv/workspace/", ServicePattern: "twms-*", LogSubdir: subdir}
		if _, err := NormalizeDiscovery(request); err == nil {
			t.Errorf("accepted invalid subdirectory %q", subdir)
		}
	}
	request := DiscoveryRequest{Root: "/srv/workspace/../other/", ServicePattern: "twms-*", LogSubdir: "logs"}
	if _, err := NormalizeDiscovery(request); err == nil {
		t.Error("accepted a root with a traversal component")
	}
}
