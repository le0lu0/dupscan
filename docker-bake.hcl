group "default" {
  targets = ["dupscan"]
}

target "dupscan" {
  context = "."
  dockerfile = "Dockerfile"
  platforms = ["linux/amd64", "linux/arm64"]
  tags = ["youuy/dupscan:latest"]
}
