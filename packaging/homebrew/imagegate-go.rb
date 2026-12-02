# Template for the tap's Formula/imagegate-go.rb. The release workflow fills in
# @VERSION@ (e.g. v0.3.1) and @REVISION@ (the tagged commit) and pushes it to the tap.
class ImagegateGo < Formula
  desc "Image server with presets and a variant cache (imgproxy + libvips)"
  homepage "https://github.com/remreren/imagegate-go"
  # git, not a tarball: imgproxy is a submodule and GitHub tarballs leave it out
  url "https://github.com/remreren/imagegate-go.git",
      tag:      "@VERSION@",
      revision: "@REVISION@"
  head "https://github.com/remreren/imagegate-go.git", branch: "main"

  depends_on "go" => :build
  depends_on "pkgconf" => :build
  depends_on "vips"

  def install
    ENV["CGO_ENABLED"] = "1"
    # libvips >= 8.19 is built without its deprecated headers; imgproxy still includes one
    ENV.append "CGO_CFLAGS", "-I#{buildpath}/packaging/vipscompat"
    system "go", "build", *std_go_args(output: bin/"imagegate", ldflags: "-s -w -X main.version=v#{version}")
  end

  test do
    assert_match "imagegate v#{version}", shell_output("#{bin}/imagegate version")
    system Formula["vips"].opt_bin/"vips", "black", testpath/"in.png", "40", "30"
    system bin/"imagegate", "render", "-options", "rs:fit:20:20/f:webp", testpath/"in.png", "-o", testpath/"out.webp"
    assert_path_exists testpath/"out.webp"
  end
end
