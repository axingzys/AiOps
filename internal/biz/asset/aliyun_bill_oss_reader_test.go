// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.

package asset

import "testing"

func TestNormalizeAliyunBillOSSEndpointOnlyAllowsOfficialHTTPS(t *testing.T) {
	valid, err := normalizeAliyunBillOSSEndpoint(&AliyunBillOSSSource{Endpoint: "https://oss-cn-hangzhou.aliyuncs.com:443"})
	if err != nil || valid != "https://oss-cn-hangzhou.aliyuncs.com:443" {
		t.Fatalf("valid official endpoint = (%q, %v)", valid, err)
	}
	for _, endpoint := range []string{
		"http://oss-cn-hangzhou.aliyuncs.com",
		"https://oss-cn-hangzhou.aliyuncs.com:8443",
		"https://oss-cn-hangzhou.example.com",
		"https://oss-cn-hangzhou.aliyuncs.com/path",
	} {
		if _, err := normalizeAliyunBillOSSEndpoint(&AliyunBillOSSSource{Endpoint: endpoint}); err == nil {
			t.Fatalf("endpoint %q should be rejected", endpoint)
		}
	}
}

func TestNormalizeAliyunBillOSSPrefixRequiresBoundedDirectory(t *testing.T) {
	if _, err := normalizeAliyunBillOSSPrefix(""); err == nil {
		t.Fatal("empty OSS prefix must be rejected")
	}
	prefix, err := normalizeAliyunBillOSSPrefix(" /billing/opshub/ ")
	if err != nil || prefix != "billing/opshub/" {
		t.Fatalf("normalized prefix = (%q, %v)", prefix, err)
	}
	if _, err := normalizeAliyunBillOSSPrefix("billing/../other"); err == nil {
		t.Fatal("parent traversal prefix must be rejected")
	}
}
