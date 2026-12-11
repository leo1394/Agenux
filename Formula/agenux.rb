class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v0.1.5.tar.gz"
  sha256 "40a4a5302255ecc4ef1f6c47c180588b5e59eab500e0bf34fda34b66c1849c25"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v0.1.5"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "5cee90a64b1d0501ce3ed575753a2ec757f0a3a17193be2f3584574b50698214"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "7f207b2971a9abc9f5f8ed41c925cf04e8c6d09afe460b6d4fcdbf6c2b465e58"
    sha256 cellar: :any,                 x86_64_linux:  "2188434fffd71d71402f43487c7d083aa1fba9a9d0b7ea5f025bbe24937d1093"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 0.1.5 (2026-12-11)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "runtime install", shell_output("#{bin}/agenux --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
