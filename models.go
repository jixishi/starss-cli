package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type pricingModel struct {
	ModelName              string   `json:"model_name"`
	Description            string   `json:"description"`
	Tags                   string   `json:"tags"`
	SupportedEndpointTypes []string `json:"supported_endpoint_types"`
	BillingPluginVariants  []struct {
		PluginKey string `json:"plugin_key"`
	} `json:"billing_plugin_variants"`
}

type pricingResponse struct {
	Data []pricingModel `json:"data"`
}

func pricingURLFor(baseURL string) string {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		raw = defaultBaseURL
	}
	u, err := url.Parse(raw)
	if err == nil && u.Scheme != "" && u.Host != "" {
		u.Path = "/api/pricing"
		u.RawQuery = ""
		u.Fragment = ""
		return u.String()
	}
	return siteURL + "api/pricing"
}

func fetchPricingModels(url string, timeout time.Duration) ([]pricingModel, error) {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var payload pricingResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if len(payload.Data) == 0 {
		return nil, fmt.Errorf("空模型列表")
	}
	return payload.Data, nil
}

func isImagePricingModel(m pricingModel) bool {
	for _, v := range m.BillingPluginVariants {
		if strings.EqualFold(v.PluginKey, "image") {
			return true
		}
	}
	for _, e := range m.SupportedEndpointTypes {
		if strings.EqualFold(e, "image-generation") {
			return true
		}
	}
	if strings.Contains(m.Tags, "文生图") || strings.Contains(m.Tags, "图生图") || strings.Contains(m.Tags, "图像生成") {
		return true
	}
	if strings.Contains(m.Description, "文生图") || strings.Contains(m.Description, "图生图") {
		return true
	}
	lower := strings.ToLower(m.ModelName + " " + m.Description)
	for _, kw := range []string{"image", "dall-e", "imagen", "flux", "seedream", "banana", "kolors"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func imageModelsFromPricing(models []pricingModel) []pricingModel {
	var images []pricingModel
	for _, m := range models {
		if isImagePricingModel(m) {
			images = append(images, m)
		}
	}
	sort.SliceStable(images, func(i, j int) bool {
		iDefault := images[i].ModelName == defaultModel
		jDefault := images[j].ModelName == defaultModel
		if iDefault != jDefault {
			return iDefault
		}
		return images[i].ModelName < images[j].ModelName
	})
	return images
}

func printDynamicModelList() {
	models, err := fetchPricingModels(pricingURLFor(defaultBaseURLValue()), 3*time.Second)
	if err != nil {
		fmt.Printf("可用图像模型: 动态获取失败（%v）；默认模型 %s，可用 --model 指定任意模型\n\n", err, defaultModel)
		return
	}
	images := imageModelsFromPricing(models)
	if len(images) == 0 {
		fmt.Printf("可用图像模型: 网关未返回图像模型（共 %d 个模型）；默认模型 %s，可用 --model 指定任意模型\n\n", len(models), defaultModel)
		return
	}
	fmt.Printf("可用图像模型（动态获取，来自网关公开价目表，共 %d 个）:\n", len(images))
	for _, m := range images {
		name := m.ModelName
		if name == defaultModel {
			name += "（默认）"
		}
		desc := strings.Join(strings.Fields(m.Description), " ")
		if desc != "" {
			fmt.Printf("  %s  %s\n", name, desc)
		} else {
			fmt.Printf("  %s\n", name)
		}
	}
	fmt.Println()
}
