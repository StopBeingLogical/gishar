#!/bin/bash

# GISHAR: Web-Based Mockup Factory Startup Script
# This script ensures the factory server is running on port 8085.

PORT=8085
PROJECT_DIR="$HOME/Nextcloud/Mneme/code/gishar"
BINARY_NAME="gishar"

echo "🎨 GISHAR Web Factory: Initializing..."

cd "$PROJECT_DIR" || { echo "❌ Error: Project directory not found at $PROJECT_DIR"; exit 1; }

# 1. Clean up port
echo "🧹 Clearing port $PORT..."
lsof -ti :$PORT | xargs kill -9 2>/dev/null || true

# 2. Build
echo "🔨 Building factory..."
go build -o "$BINARY_NAME" main.go || { echo "❌ Error: Build failed"; exit 1; }

# 3. Start
echo "🚀 Starting factory on http://localhost:$PORT..."
nohup ./"$BINARY_NAME" -port=$PORT "$@" > server.log 2>&1 &

# 4. Success check
sleep 2
if lsof -Pi :$PORT -sTCP:LISTEN -t >/dev/null ; then
    echo "✅ Web Factory is LIVE at http://localhost:$PORT"
    echo "🚀 Trigger generations directly from the web UI."
else
    echo "❌ Error: Factory failed to start. Check $PROJECT_DIR/server.log"
    exit 1
fi
