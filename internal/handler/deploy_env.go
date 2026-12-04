package handler

import (
	"os"
	"strings"
)

// 部署环境标识，由 compose 注入。前端用户卡片据此展示当前环境。
const envDeployEnv = "WEKNORA_DEPLOY_ENV"

func deployEnv() string {
	if v := strings.TrimSpace(os.Getenv(envDeployEnv)); v != "" {
		return v
	}
	return "unknown"
}
