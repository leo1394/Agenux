class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.12.tar.gz"
  sha256 "5b19110d9717055be3de734090509ceb02a920d090a35b408d737c10a34c73ea"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.12"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "cc1048ffb1c12242b3a3887677578935810ea8c7120826f7bd46e2a7e86b7979"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "a0b39725501f9f31a91d69927108bdc6a478817315f3e46775e62cf68cf4d165"
    sha256 cellar: :any,                 x86_64_linux:  "589148e459255679d76ff9df471b90780bbeb75cd4f129e7d6a1def9985aeb3e"
  end

  depends_on "go" => :build

  def install
    flags = build.head? ? "-X main.version=dev" : ""
    system "go", "build", *std_go_args(ldflags: flags), "./cmd/agenux"
    %w[agenux-exec agenux-install agenux-state-check].each do |program|
      system "go", "build", *std_go_args(output: bin/program), "./cmd/#{program}"
    end
    (libexec/"agenux").install "bridge.ts", "requirements.txt"
    doc.install "LICENSE", "NOTICE"
  end

  test do
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.13 (2026-12-25)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "piEntryPresent", shell_output("#{bin}/agenux doctor")
    assert_match "macOS", shell_output("#{bin}/agenux upgrade --help")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "agenux consumer bind", shell_output("#{bin}/agenux consumer bind --help")
    assert_match "agenux consumer refresh", shell_output("#{bin}/agenux consumer refresh --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
