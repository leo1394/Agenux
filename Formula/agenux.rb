class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v0.1.4.tar.gz"
  sha256 "d9fbe5a11d954ed1c4a6d57d69e5b7262290c783ebfc819f4e4893cedaad4311"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v0.1.4"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "ea168eabc48d440d113bdd17be5a9d1f2242162a9e241e989f6cf29efd05ea0c"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "6caf00d19246a0db7db7054025e1c3ef6e8afd00c92f60dacb833ce7fae938fd"
    sha256 cellar: :any,                 x86_64_linux:  "143944b441036f76fecc9bc2c8c78c24a2ebd4603d0a37025c0526dce9e29ab5"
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
