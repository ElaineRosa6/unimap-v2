---
description: "Connect to remote server via SSH. Uses pre-configured SSH key for the Tencent cloud server."
---

# SSH to Remote Server

Connect to the remote server via SSH.

## Usage

```
/ssh-server
```

## What This Command Does

1. Connect to the remote server using SSH
2. Execute commands on the remote server
3. Return results to the local session

## Server Configuration

- **Server IP**: 132.232.231.41
- **SSH Key**: ~/.ssh/racknerd_key
- **User**: root

## Implementation

```bash
# SSH command template
SSH_CMD="ssh -i ~/.ssh/racknerd_key -o StrictHostKeyChecking=no root@132.232.231.41"

# Example: Check server status
echo "Checking server status..."
$SSH_CMD "uptime && df -h && free -m"

# Example: List files in /tools
echo "Listing /tools directory..."
$SSH_CMD "ls -la /tools/"
```

## Common Operations

### Check Server Status
```bash
ssh -i ~/.ssh/racknerd_key -o StrictHostKeyChecking=no root@132.232.231.41 "uptime && df -h && free -m"
```

### List Running Services
```bash
ssh -i ~/.ssh/racknerd_key -o StrictHostKeyChecking=no root@132.232.231.41 "systemctl list-units --type=service --state=running"
```

### Check Disk Usage
```bash
ssh -i ~/.ssh/racknerd_key -o StrictHostKeyChecking=no root@132.232.231.41 "df -h"
```

### View Logs
```bash
ssh -i ~/.ssh/racknerd_key -o StrictHostKeyChecking=no root@132.232.231.41 "journalctl -u <service-name> --since '1 hour ago'"
```

## Related Commands

- `/status` - Check local project status

## Notes

- This command uses the pre-configured SSH key.
- Use `StrictHostKeyChecking=no` to avoid host key verification prompts.
- For sensitive operations, verify the command before execution.
