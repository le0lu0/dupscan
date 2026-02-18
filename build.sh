#!/bin/bash

# Configuration
APP_NAME="dupscan"
OUTPUT_DIR="bin"
DEFAULT_PLATFORMS=("darwin/amd64" "darwin/arm64" "linux/amd64" "linux/arm64" "windows/amd64")

# Default settings
MODE="dev"
TARGET_PLATFORMS=()

# Parse arguments
while [[ $# -gt 0 ]]; do
  case $1 in
    --release)
      MODE="release"
      shift
      ;;
    --dev)
      MODE="dev"
      shift
      ;;
    all)
      TARGET_PLATFORMS=("${DEFAULT_PLATFORMS[@]}")
      shift
      ;;
    image)
      # Build docker image
      echo "🐳 Building Docker image..."
      docker buildx bake --push
      exit 0
      ;;
    */*)
      # Assume argument is platform (os/arch)
      TARGET_PLATFORMS+=("$1")
      shift
      ;;
    *)
      echo "Unknown argument: $1"
      echo "Usage: $0 [--release|--dev] [all | os/arch ...]"
      exit 1
      ;;
  esac
done

# If no platform specified, build for current OS/Arch
if [ ${#TARGET_PLATFORMS[@]} -eq 0 ]; then
  CURRENT_OS=$(go env GOOS)
  CURRENT_ARCH=$(go env GOARCH)
  TARGET_PLATFORMS=("$CURRENT_OS/$CURRENT_ARCH")
fi

# Set build flags based on mode
LDFLAGS=""
if [ "$MODE" == "release" ]; then
  # -s: disable symbol table
  # -w: disable DWARF generation
  LDFLAGS="-s -w"
  echo "🚀 Building in RELEASE mode (stripped, optimized)..."
else
  echo "🛠️  Building in DEV mode..."
fi

# Clean output directory
mkdir -p "$OUTPUT_DIR"

# Build Frontend
echo "----------------------------------------"
echo "🎨 Building Frontend..."
if [ -d "web" ]; then
  cd web
  if [ ! -d "node_modules" ]; then
    echo "   📦 Installing dependencies..."
    npm install
  fi
  echo "   🏗️  Running npm build..."
  npm run build
  cd ..
  echo "   ✅ Frontend build complete."
else
  echo "   ⚠️  'web' directory not found, skipping frontend build."
fi

# Build function
build() {
  local os=$1
  local arch=$2
  local output_name="$APP_NAME-$os-$arch"
  
  if [ "$os" == "windows" ]; then
    output_name="${output_name}.exe"
  fi

  echo "📦 Building for $os/$arch..."
  
  # Environment variables for cross-compilation
  # CGO_ENABLED=0 is critical for static binaries with modernc.org/sqlite
  export CGO_ENABLED=0
  export GOOS=$os
  export GOARCH=$arch

  if go build -ldflags "$LDFLAGS" -o "$OUTPUT_DIR/$output_name" .; then
    echo "   ✅ Success: $OUTPUT_DIR/$output_name"
  else
    echo "   ❌ Failed to build for $os/$arch"
    exit 1
  fi
}

# Execute builds
echo "----------------------------------------"
for platform in "${TARGET_PLATFORMS[@]}"; do
  # Split platform string by "/"
  IFS="/" read -r -a parts <<< "$platform"
  OS="${parts[0]}"
  ARCH="${parts[1]}"
  
  build "$OS" "$ARCH"
done

echo "----------------------------------------"
echo "🎉 Build complete! Check '$OUTPUT_DIR/' directory."
