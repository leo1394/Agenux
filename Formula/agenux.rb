class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.0.tar.gz"
  sha256 "e6a0a6b3cc4940a7b90eaf3fee8a9bd9672462c1b9ab9f5d3000380444fbf559"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.0"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "e4c417ae1775967066493d73fa33605c24512b3a4b3fe47ce879b4749d58abb4"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "8801b6cc3e14c43ba5b0df139005f9dcba1927689778c4ddc4d1b91ebb564b09"
    sha256 cellar: :any,                 x86_64_linux:  "268b1175037024f9795ef40234001e4384d1e0a0fb9abd31057faeda491e91d8"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.1 (2026-12-19)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
