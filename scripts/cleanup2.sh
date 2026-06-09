#!/bin/bash
# UniMap v2 清理残留引用脚本

set -e

echo "=== 清理残留引用 ==="

# 需要删除的 service 文件
SERVICE_FILES=(
    "internal/service/tamper_app_service.go"
    "internal/service/monitor_app_service.go"
    "internal/service/monitor_port_scan_service.go"
    "internal/service/screenshot_app_service.go"
    "internal/service/service_extra2_test.go"
)

# 需要删除的 web 文件
WEB_FILES=(
    "web/query_cookie_helpers_test.go"
    "web/cookie_handlers.go"
    "web/cookie_handlers_test.go"
)

# 需要删除的 adapter 文件
ADAPTER_FILES=(
    "internal/adapter/web_only_base.go"
)

echo "将删除以下 service 文件："
for f in "${SERVICE_FILES[@]}"; do
    echo "  - $f"
done

echo ""
echo "将删除以下 web 文件："
for f in "${WEB_FILES[@]}"; do
    echo "  - $f"
done

echo ""
echo "将删除以下 adapter 文件："
for f in "${ADAPTER_FILES[@]}"; do
    echo "  - $f"
done

echo ""
read -p "确认删除？(y/N) " confirm
if [[ $confirm != "y" && $confirm != "Y" ]]; then
    echo "已取消"
    exit 0
fi

echo ""
echo "开始删除..."

# 删除 service 文件
for f in "${SERVICE_FILES[@]}"; do
    if [ -f "$f" ]; then
        rm -f "$f"
        echo "已删除 $f"
    fi
done

# 删除 web 文件
for f in "${WEB_FILES[@]}"; do
    if [ -f "$f" ]; then
        rm -f "$f"
        echo "已删除 $f"
    fi
done

# 删除 adapter 文件
for f in "${ADAPTER_FILES[@]}"; do
    if [ -f "$f" ]; then
        rm -f "$f"
        echo "已删除 $f"
    fi
done

echo ""
echo "=== 清理完成 ==="
echo ""
echo "请运行以下命令验证："
echo "  go build ./..."
