---
description: "Run the unimap-v2 project. Builds and starts the application server."
---

# Run Project

Build and run the unimap-v2 application.

## Usage

```
/run
```

## What This Command Does

1. Check if the project builds successfully
2. Kill any existing process on the default port (if running)
3. Start the application server
4. Report startup status

## Implementation

```bash
# Build the project first
echo "Building project..."
go build -o ./bin/unimap-v2 ./cmd/server 2>&1
if [[ $? -ne 0 ]]; then
  echo "Build failed. Run /go-build to fix errors."
  exit 1
fi

# Check if port 8080 is in use and kill existing process
port=8080
pid=$(netstat -ano | grep ":$port.*LISTENING" | head -1 | awk '{print $5}')
if [[ -n "$pid" ]]; then
  echo "Stopping existing process on port $port (PID: $pid)..."
  taskkill //F //PID $pid 2>/dev/null
  sleep 2
fi

# Start the application
echo "Starting unimap-v2 on port $port..."
./bin/unimap-v2 &
sleep 3

# Check if it's running
if netstat -ano | grep -q ":$port.*LISTENING"; then
  echo "✓ Server started successfully on http://localhost:$port"
else
  echo "✗ Server failed to start. Check logs for errors."
fi
```

## Configuration

- Default port: 8080
- Binary output: `./bin/unimap-v2`
- Entry point: `./cmd/server`

## Related Commands

- `/go-build` - Fix build errors
- `/go-test` - Run tests
- `/status` - Check project status

## Notes

- This command builds the binary before running.
- If the build fails, it will suggest running `/go-build`.
- Existing processes on the port are automatically stopped.
