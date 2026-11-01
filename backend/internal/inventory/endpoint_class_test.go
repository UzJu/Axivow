package inventory

import "testing"

func TestClassifyEndpoint(t *testing.T) {
	cases := []struct {
		name    string
		address string
		want    EndpointAddressClass
	}{
		{"官方 Anthropic", "https://api.anthropic.com/v1/messages", EndpointClassOfficial},
		{"官方 OpenAI 大小写与端口", "https://API.OPENAI.COM:443/v1", EndpointClassOfficial},
		{"官方 DeepSeek 裸域名", "api.deepseek.com", EndpointClassOfficial},
		{"官方 Moonshot 国际站", "https://api.moonshot.ai/v1", EndpointClassOfficial},
		{"官方 智谱", "https://open.bigmodel.cn/api/paas/v4", EndpointClassOfficial},
		{"官方 百度千帆", "https://qianfan.baidubce.com/v2", EndpointClassOfficial},
		{"官方 腾讯混元", "https://api.hunyuan.cloud.tencent.com/v1", EndpointClassOfficial},
		{"官方 讯飞星火", "https://spark-api-open.xf-yun.com/v1", EndpointClassOfficial},
		{"云平台 Azure OpenAI", "https://contoso.openai.azure.com/openai/deployments/gpt", EndpointClassOfficial},
		{"云平台 Azure AI Foundry", "https://contoso.services.ai.azure.com/models", EndpointClassOfficial},
		{"云平台 Azure 认知服务", "https://contoso.cognitiveservices.azure.com/openai", EndpointClassOfficial},
		{"云平台 百炼美区", "https://dashscope-us.aliyuncs.com/compatible-mode/v1", EndpointClassOfficial},
		{"云平台 AWS Bedrock", "https://bedrock-runtime.us-east-1.amazonaws.com", EndpointClassOfficial},
		{"云平台 GCP Vertex", "https://us-central1-aiplatform.googleapis.com", EndpointClassOfficial},
		{"云平台 阿里百炼", "https://dashscope.aliyuncs.com/compatible-mode/v1", EndpointClassOfficial},
		{"云平台 火山方舟", "https://ark.cn-beijing.volces.com/api/v3", EndpointClassOfficial},
		{"聚合平台 OpenRouter", "https://openrouter.ai/api/v1", EndpointClassAggregator},
		{"聚合平台 SiliconFlow", "https://api.siliconflow.cn/v1", EndpointClassAggregator},
		{"聚合平台 Groq", "https://api.groq.com/openai/v1", EndpointClassAggregator},
		{"聚合平台 Hugging Face", "https://router.huggingface.co/v1", EndpointClassAggregator},
		{"未知公网域名", "https://llm-gateway.example.com/v1", EndpointClassRelay},
		{"官方域名后缀伪装", "https://api.openai.com.relay.example/v1", EndpointClassRelay},
		{"回环地址", "http://127.0.0.1:11434/v1", EndpointClassSelfHosted},
		{"localhost", "http://localhost:8000/v1", EndpointClassSelfHosted},
		{"私网 10/8", "http://10.1.2.3/v1", EndpointClassSelfHosted},
		{"私网 172.16/12", "http://172.20.0.8:8080/v1", EndpointClassSelfHosted},
		{"私网 192.168/16", "http://192.168.1.20/v1", EndpointClassSelfHosted},
		{"mDNS 域名", "http://ollama.local/v1", EndpointClassSelfHosted},
		{"单标签主机名", "http://litellm:4000/v1", EndpointClassSelfHosted},
		{"空白地址", "   ", EndpointClassUnknown},
		{"非法地址", "not a url", EndpointClassUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyEndpoint(tc.address); got != tc.want {
				t.Fatalf("ClassifyEndpoint(%q) = %q，期望 %q", tc.address, got, tc.want)
			}
		})
	}
}

func TestClassifyAddresses(t *testing.T) {
	single := ClassifyAddresses([]string{"https://api.openai.com/v1", "https://api.openai.com/v1"})
	if single.Class != EndpointClassOfficial || len(single.Classes) != 1 ||
		single.Classes[0].Class != EndpointClassOfficial || single.Classes[0].Count != 1 {
		t.Fatalf("单一类别 = %+v", single)
	}

	mixed := ClassifyAddresses([]string{
		"https://api.openai.com/v1",
		"https://relay.example.com/v1",
		"https://api.openai.com/v1/",
		"",
	})
	if mixed.Class != EndpointClassMixed || len(mixed.Classes) != 2 {
		t.Fatalf("混合类别 = %+v", mixed)
	}
	if mixed.Classes[0].Class != EndpointClassRelay || mixed.Classes[0].Count != 1 ||
		mixed.Classes[1].Class != EndpointClassOfficial || mixed.Classes[1].Count != 2 {
		t.Fatalf("混合明细顺序 = %+v", mixed.Classes)
	}

	none := ClassifyAddresses(nil)
	if none.Class != EndpointClassUnknown || len(none.Classes) != 0 {
		t.Fatalf("无地址 = %+v", none)
	}
}

func TestValidEndpointAddressClass(t *testing.T) {
	valid := []EndpointAddressClass{
		EndpointClassOfficial,
		EndpointClassAggregator,
		EndpointClassSelfHosted,
		EndpointClassRelay,
		EndpointClassUnknown,
		EndpointClassMixed,
	}
	for _, class := range valid {
		if !ValidEndpointAddressClass(class) {
			t.Fatalf("%q 应为合法筛选值", class)
		}
	}
	if ValidEndpointAddressClass("third_party") {
		t.Fatal("未知类别不应通过校验")
	}
}

func TestSummarizeModelAddressClasses(t *testing.T) {
	items := []ModelEndpointUsage{
		{Key: "official", Addresses: []string{"https://api.openai.com/v1"}},
		{Key: "relay", Addresses: []string{"https://relay.example.com/v1"}},
		{Key: "mixed", Addresses: []string{"https://api.openai.com/v1", "https://relay.example.com/v1"}},
		{Key: "self", Addresses: []string{"http://127.0.0.1:11434/v1"}},
		{Key: "none"},
	}
	classes, relay := SummarizeModelAddressClasses(items)
	if relay != 2 {
		t.Fatalf("第三方中转模型数 = %d，期望 2（纯中转 + 混合）", relay)
	}
	want := []EndpointClassCount{
		{Class: EndpointClassRelay, Count: 1},
		{Class: EndpointClassMixed, Count: 1},
		{Class: EndpointClassSelfHosted, Count: 1},
		{Class: EndpointClassOfficial, Count: 1},
		{Class: EndpointClassUnknown, Count: 1},
	}
	if len(classes) != len(want) {
		t.Fatalf("分类计数 = %+v", classes)
	}
	for i := range want {
		if classes[i] != want[i] {
			t.Fatalf("分类计数 = %+v，期望 %+v", classes, want)
		}
	}
}

func TestClassifyEndpointMetadata(t *testing.T) {
	if got := ClassifyEndpointMetadata(map[string]any{"endpoint": "https://api.anthropic.com"}); got != EndpointClassOfficial {
		t.Fatalf("endpoint 证据 = %q", got)
	}
	if got := ClassifyEndpointMetadata(map[string]any{"base_url": "https://relay.example.com/v1"}); got != EndpointClassRelay {
		t.Fatalf("base_url 证据 = %q", got)
	}
	if got := ClassifyEndpointMetadata(map[string]any{"model": "claude"}); got != EndpointClassUnknown {
		t.Fatalf("无地址证据 = %q", got)
	}
	if got := ClassifyEndpointMetadata(nil); got != EndpointClassUnknown {
		t.Fatalf("空元数据 = %q", got)
	}
}
