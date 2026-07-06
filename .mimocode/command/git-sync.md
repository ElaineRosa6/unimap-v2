---
description: "Sync local repository with remote GitHub. Pulls latest changes from the current branch's remote tracking branch."
---

# Git Sync

Pull the latest changes from the remote repository for the current branch.

## Usage

```
/git-sync
```

## What This Command Does

1. Check current branch and remote status
2. Stash any uncommitted changes (if needed)
3. Pull latest from remote tracking branch
4. Restore stashed changes (if any)
5. Report sync status

## Implementation

```bash
# Check current branch
current_branch=$(git branch --show-current)

# Check if there are uncommitted changes
if [[ -n $(git status --porcelain) ]]; then
  echo "Stashing uncommitted changes..."
  git stash push -m "Auto-stash before sync"
  stashed=true
fi

# Pull latest changes
echo "Pulling latest from origin/$current_branch..."
git pull origin "$current_branch"

# Restore stashed changes if we stashed
if [[ "$stashed" == "true" ]]; then
  echo "Restoring stashed changes..."
  git stash pop
fi

# Show status
echo ""
echo "Sync complete. Current status:"
git status --short
```

## Related Commands

- `/git-commit` - Commit and push changes
- `/status` - Check project status

## Notes

- This command only pulls; it does not push.
- If there are merge conflicts, they will need to be resolved manually.
- Uncommitted changes are stashed and restored automatically.
