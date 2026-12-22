class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.5.tar.gz"
  sha256 "b1e07a5e8e8eb499d2a65e73c60d70f308f3add93bf693f171922ca80b28edca"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.5"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "294b3b71684bde1d412ebc972c6373e5999debc8b0a9a3edab6ac60e3d442da2"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "0e3f4db41fec415620ce0dd06ce5d457d20e8c92e8b902dcd20d6f79ec8044de"
    sha256 cellar: :any,                 x86_64_linux:  "6169ee344e316f8cdb940379d95cf8003b3da203335a100149bf18fde1e78d8f"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.5 (2026-12-22)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "agenux consumer bind", shell_output("#{bin}/agenux consumer bind --help")
    assert_match "agenux consumer refresh", shell_output("#{bin}/agenux consumer refresh --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
