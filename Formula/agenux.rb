class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v0.1.6.tar.gz"
  sha256 "5c7e1c9056aad6ecc1b101135708a7c909ee5bb4592395f48daaf5ac3149a8ad"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v0.1.6"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "d36f7b45afff89eba28c69e96b6b75d3a49a0e009ef422aa6d93d32c02971d3b"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "c3db6fd6ac15d8bba74b062a46e89a9984fbd795ac640b8e10f8d8c5de1b4933"
    sha256 cellar: :any,                 x86_64_linux:  "4401829676a293f807f03d9292e9fad9de06e645edd7f929d91c09b872bf7730"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 0.1.6 (2026-12-11)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "runtime install", shell_output("#{bin}/agenux --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
