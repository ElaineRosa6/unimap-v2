---
description: "Check project status. Shows git status, build status, test results, and outstanding tasks."
---

# Project Status

Get a comprehensive overview of the project's current state.

## Usage

```
/status
```

## What This Command Does

1. Check git status and branch information
2. Check if the project builds successfully
3. Run quick tests
4. Check for any outstanding issues
5. Provide a summary report

## Implementation

```bash
echo "=== Project Status Report ==="
echo ""

# 1. Git Status
echo "📁 Git Status:"
echo "  Branch: $(git branch --show-current)"
echo "  Remote: $(git remote get-url origin 2>/dev/null || echo 'No remote configured')"
echo ""

# Check for uncommitted changes
uncommitted=$(git status --porcelain | wc -l)
if [[ $uncommitted -gt 0 ]]; then
  echo "  ⚠️  $uncommitted uncommitted changes"
  git status --short | head -5
  if [[ $uncommitted -gt 5 ]]; then
    echo "  ... and $((uncommitted - 5)) more files"
  fi
else
  echo "  ✓ Working directory clean"
fi
echo ""

# Check if ahead/behind remote
ahead=$(git rev-list --count @{upstream}..HEAD 2>/dev/null || echo "0")
behind=$(git rev-list --count HEAD..@{upstream} 2>/dev/null || echo "0")
if [[ $ahead -gt 0 ]]; then
  echo "  ⚠️  $ahead commits ahead of remote"
fi
if [[ $behind -gt 0 ]]; then
  echo "  ⚠️  $behind commits behind remote"
fi
echo ""

# 2. Build Status
echo "🔨 Build Status:"
if go build ./... 2>&1 | grep -q "error"; then
  echo "  ❌ Build failed"
  go build ./... 2>&1 | head -3
else
  echo "  ✓ Build successful"
fi
echo ""

# 3. Test Status
echo "🧪 Test Status:"
test_output=$(go test ./... 2>&1 | tail -5)
if echo "$test_output" | grep -q "FAIL"; then
  echo "  ❌ Some tests failed"
  echo "$test_output" | grep "FAIL" | head -3
else
  echo "  ✓ Tests passing"
fi
echo ""

# 4. Recent Activity
echo "📝 Recent Commits (last 5):"
git log --oneline -5
echo ""

# 5. Summary
echo "📊 Summary:"
echo "  - Branch: $(git branch --show-current)"
echo "  - Changes: $uncommitted uncommitted"
echo "  - Build: $(go build ./... 2>&1 | grep -q "error" && echo "FAILED" || echo "OK")"
echo "  - Tests: $(go test ./... 2>&1 | grep -q "FAIL" && echo "FAILED" || echo "OK")"
```

## Related Commands

- `/git-sync` - Pull latest changes
- `/git-commit` - Commit and push changes
- `/go-build` - Fix build errors
- `/go-test` - Run tests

## Notes

- This command provides a quick snapshot of project health.
- Use it to understand what needs attention before starting work.
- For detailed audit, use the `qa-security-audit` skill.
