---
description: "Commit all changes and push to GitHub. Stages, commits, and pushes in one operation."
---

# Git Commit and Push

Commit all changes and push to the remote repository.

## Usage

```
/git-commit
```

## What This Command Does

1. Check for uncommitted changes
2. Stage all changes
3. Create a commit with a descriptive message
4. Push to remote repository
5. Report commit and push status

## Implementation

```bash
# Check if there are changes to commit
if [[ -z $(git status --porcelain) ]]; then
  echo "No changes to commit."
  exit 0
fi

# Show what will be committed
echo "Changes to be committed:"
git status --short

# Stage all changes
git add -A

# Get current branch name
current_branch=$(git branch --show-current)

# Generate commit message based on changes
changed_files=$(git diff --cached --name-only)
file_count=$(echo "$changed_files" | wc -l)

# Create commit message
if [[ $file_count -eq 1 ]]; then
  commit_msg="Update $(basename $(echo "$changed_files" | head -1))"
else
  commit_msg="Update $file_count files"
fi

# Add timestamp
commit_msg="$commit_msg ($(date +'%Y-%m-%d %H:%M'))"

# Commit
echo ""
echo "Committing: $commit_msg"
git commit -m "$commit_msg"

# Push to remote
echo ""
echo "Pushing to origin/$current_branch..."
git push origin "$current_branch"

# Show result
echo ""
echo "✓ Changes committed and pushed successfully"
git log --oneline -1
```

## Commit Message Format

- Single file: `Update <filename> (YYYY-MM-DD HH:MM)`
- Multiple files: `Update N files (YYYY-MM-DD HH:MM)`

## Related Commands

- `/git-sync` - Pull latest changes
- `/status` - Check project status

## Notes

- This command commits ALL staged and unstaged changes.
- Commit messages are auto-generated based on file count.
- For more control, use git commands directly.
