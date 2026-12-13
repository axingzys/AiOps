package availabilityprobe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jhump/protoreflect/desc/protoparse"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/dynamicpb"
)

func mongodbProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "abnormal", Message: "MongoDB 连接、认证或只读命令失败"}
	opts := options.Client().SetHosts([]string{c.Target}).SetConnectTimeout(time.Duration(c.Timeout) * time.Second).SetServerSelectionTimeout(time.Duration(c.Timeout) * time.Second).SetSocketTimeout(time.Duration(c.Timeout) * time.Second).SetMaxPoolSize(1).SetRetryReads(false)
	if c.DialContext != nil {
		opts.SetDirect(true).SetDialer(c.DialContext)
	}
	if c.Username != "" {
		source := c.Options.Database
		if source == "" {
			source = "admin"
		}
		opts.SetAuth(options.Credential{Username: c.Username, Password: c.Password, AuthSource: source})
	}
	if c.Options.TLSEnabled {
		opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: !c.VerifyTLS})
	}
	client, e := mongo.Connect(ctx, opts)
	if e != nil {
		return fail
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = client.Disconnect(closeCtx)
	}()
	db := c.Options.Database
	if db == "" {
		db = "admin"
	}
	command := bson.D{{Key: "ping", Value: 1}}
	if c.Options.MongoCommand != "" {
		var m map[string]any
		if json.Unmarshal([]byte(c.Options.MongoCommand), &m) != nil {
			return Result{Status: "unknown", Message: "MongoDB 命令格式无效"}
		}
		for _, key := range []string{"ping", "hello", "serverStatus", "dbStats", "connectionStatus"} {
			if value, ok := m[key]; ok {
				command = bson.D{{Key: key, Value: value}}
				delete(m, key)
				break
			}
		}
		for k, v := range m {
			command = append(command, bson.E{Key: k, Value: v})
		}
	}
	var data bson.M
	if client.Database(db).RunCommand(ctx, command).Decode(&data) != nil {
		return fail
	}
	raw, e := json.Marshal(data)
	if e != nil || len(raw) > MaxBody {
		return Result{Status: "abnormal", Message: "MongoDB 命令响应超出读取上限"}
	}
	r := Result{Status: "normal", Message: "MongoDB 只读命令正常", Observed: "命令执行成功"}
	if len(c.Options.Conditions) > 0 {
		if !MatchConditions(raw, c.Options) {
			r.Status = "abnormal"
			r.Message = "MongoDB 返回值不符合条件"
		}
		if v, ok := JSONObserved(raw, Options{JSONPointer: c.Options.Conditions[0].Pointer}); ok {
			r.Observed = ObservedText(v)
		}
	}
	return r
}

func grpcProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "abnormal", Message: "gRPC 连接、调用或响应检查失败"}
	parser := protoparse.Parser{Accessor: protoparse.FileContentsFromMap(map[string]string{"monitor.proto": c.Options.GRPCProto}), IncludeSourceCodeInfo: false}
	files, e := parser.ParseFiles("monitor.proto")
	if e != nil || len(files) != 1 {
		return Result{Status: "unknown", Message: "Protobuf 定义无法解析，请包含消息和服务定义"}
	}
	service := files[0].FindService(c.Options.GRPCService)
	if service == nil {
		return Result{Status: "unknown", Message: "Protobuf 中未找到指定服务"}
	}
	method := service.FindMethodByName(c.Options.GRPCMethod)
	if method == nil || method.IsClientStreaming() || method.IsServerStreaming() {
		return Result{Status: "unknown", Message: "请选择存在的 gRPC 单次请求方法"}
	}
	input := dynamicpb.NewMessage(method.GetInputType().UnwrapMessage())
	body := c.Request.Body
	if body == "" {
		body = "{}"
	}
	if protojson.Unmarshal([]byte(body), input) != nil {
		return Result{Status: "unknown", Message: "gRPC 请求 JSON 与消息定义不匹配"}
	}
	var tc credentials.TransportCredentials = insecure.NewCredentials()
	if c.Options.TLSEnabled {
		cfg, e := probeTLS(c, "")
		if e != nil {
			return Result{Status: "unknown", Message: "TLS 凭据配置无效"}
		}
		tc = credentials.NewTLS(cfg)
	}
	target := c.Target
	dialOptions := []grpc.DialOption{grpc.WithTransportCredentials(tc), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(MaxBody), grpc.MaxCallSendMsgSize(MaxBody))}
	if c.DialContext != nil {
		target = "passthrough:///" + c.Target
		dialOptions = append(dialOptions, grpc.WithNoProxy(), grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			return c.DialContext(ctx, "tcp", addr)
		}))
	}
	conn, e := grpc.NewClient(target, dialOptions...)
	if e != nil {
		return fail
	}
	defer conn.Close()
	headers := requestHeaders(c)
	request := &http.Request{Header: headers}
	if c.AuthMethod == "basic" {
		request.SetBasicAuth(c.Username, c.Password)
	}
	if c.AuthMethod == "oauth2" {
		tr, e := probeTransport(ctx, c)
		if e != nil {
			return Result{Status: "unknown", Message: "OAuth2 连接配置无效"}
		}
		defer tr.CloseIdleConnections()
		if applyHTTPAuth(ctx, request, c, tr) != nil {
			return Result{Status: "unknown", Message: "OAuth2 令牌获取失败"}
		}
	}
	md := metadata.MD{}
	for k, values := range headers {
		if strings.EqualFold(k, "Content-Type") {
			continue
		}
		md[strings.ToLower(k)] = values
	}
	ctx = metadata.NewOutgoingContext(ctx, md)
	output := dynamicpb.NewMessage(method.GetOutputType().UnwrapMessage())
	if conn.Invoke(ctx, "/"+strings.TrimPrefix(c.Options.GRPCService, "/")+"/"+c.Options.GRPCMethod, input, output) != nil {
		return fail
	}
	raw, e := protojson.Marshal(output)
	if e != nil {
		return fail
	}
	r := Result{Status: "normal", Message: "gRPC 调用正常", Observed: ObservedText(string(raw))}
	if (c.Options.Keyword != "" && strings.Contains(string(raw), c.Options.Keyword) == c.Options.InvertKeyword) || (len(c.Options.Conditions) > 0 && !MatchConditions(raw, c.Options)) {
		r.Status = "abnormal"
		r.Message = "gRPC 响应不符合条件"
	}
	return r
}
