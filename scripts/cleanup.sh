#!/bin/bash
# UniMap v2 精简脚本
# 用途：删除不需要的模块，保留核心功能

set -e

echo "=== UniMap v2 代码精简 ==="
echo ""

# 需要删除的 internal 模块
INTERNAL_MODULES=(
    "internal/alerting"
    "internal/backup"
    "internal/distributed"
    "internal/exporter"
    "internal/monitoring"
    "internal/scheduler"
    "internal/screenshot"
    "internal/tamper"
    "internal/proxypool"
)

# 需要删除的 web 文件
WEB_FILES=(
    "web/alerting_e2e_test.go"
    "web/backup_handlers.go"
    "web/backup_handlers_test.go"
    "web/bridge_handlers_test.go"
    "web/bridge_state.go"
    "web/cdp_handlers.go"
    "web/cdp_handlers_test.go"
    "web/cdp_util_test.go"
    "web/distributed_state.go"
    "web/health_distributed_test.go"
    "web/monitor_handlers.go"
    "web/monitor_handlers_test.go"
    "web/node_auth.go"
    "web/node_auth_test.go"
    "web/node_handlers.go"
    "web/node_handlers_test.go"
    "web/node_task_handlers.go"
    "web/node_task_handlers_test.go"
    "web/scheduler_handlers.go"
    "web/scheduler_handlers_test.go"
    "web/screenshot_bridge_handlers.go"
    "web/screenshot_bridge_handlers_test.go"
    "web/screenshot_bridge_mock.go"
    "web/screenshot_handlers.go"
    "web/screenshot_handlers_test.go"
    "web/screenshot_helpers_test.go"
    "web/tamper_handlers.go"
    "web/tamper_handlers_test.go"
    "web/websocket_handlers.go"
    "web/websocket_handlers_test.go"
)

echo "将删除以下 internal 模块："
for mod in "${INTERNAL_MODULES[@]}"; do
    echo "  - $mod"
done
echo ""

echo "将删除以下 web 文件："
for file in "${WEB_FILES[@]}"; do
    echo "  - $file"
done
echo ""

read -p "确认删除？(y/N) " confirm
if [[ $confirm != "y" && $confirm != "Y" ]]; then
    echo "已取消"
    exit 0
fi

echo ""
echo "开始删除..."

# 删除 internal 模块
for mod in "${INTERNAL_MODULES[@]}"; do
    if [ -d "$mod" ]; then
        rm -rf "$mod"
        echo "已删除 $mod"
    fi
done

# 删除 web 文件
for file in "${WEB_FILES[@]}"; do
    if [ -f "$file" ]; then
        rm -f "$file"
        echo "已删除 $file"
    fi
done

echo ""
echo "=== 精简完成 ==="
echo ""
echo "请运行以下命令验证："
echo "  go build ./..."
echo "  go test ./..."
