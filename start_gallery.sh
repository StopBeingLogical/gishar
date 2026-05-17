#!/bin/bash

# GISHAR: Agentic Mockup Gallery Startup Script
# This script ensures the gallery server is running on the stable port 8085.

PORT=8085
PROJECT_DIR="$HOME/Nextcloud/Mneme/code/gishar"
BINARY_NAME="gishar"

echo "🎨 GISHAR Design Factory: Initializing Gallery..."

cd "$PROJECT_DIR" || { echo "❌ Error: Project directory not found at $PROJECT_DIR"; exit 1; }

# 1. Clean up any existing instances on the port
echo "🧹 Clearing port $PORT..."
lsof -ti :$PORT | xargs kill -9 2>/dev/null || true

# 2. Build the latest version
echo "🔨 Building binary..."
go build -o "$BINARY_NAME" main.go || { echo "❌ Error: Build failed"; exit 1; }

# 3. Start the server in the background
echo "🚀 Starting server on http://localhost:$PORT..."
nohup ./"$BINARY_NAME" -port=$PORT > server.log 2>&1 &

# 4. Success message
sleep 2
if lsof -Pi :$PORT -sTCP:LISTEN -t >/dev/null ; then
    echo "✅ Gallery is LIVE at http://localhost:$PORT"
    echo "📂 Output directory: $PROJECT_DIR/output"
    echo "📜 Logs: $PROJECT_DIR/server.log"
else
    echo "❌ Error: Server failed to start. Check $PROJECT_DIR/server.log"
    exit 1
fi
