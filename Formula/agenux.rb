class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.4.tar.gz"
  sha256 "461c5bbce2e67e9c7039ee7d8d54e1ff8dcfb6b1bcbc584c4e463ee619d8a416"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.4"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "a7ee8657f15c67bb73b62763c1ad9a9c8190f2f0c3755af9e5a983709872e653"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "26033feafa05513d01943da11926f00e88e9dd3d8cf97964ab6a2b8293abbd4a"
    sha256 cellar: :any,                 x86_64_linux:  "46dba9c49a095d5b0c5c496d62733e4967e4c789f20a98a7e5a62e7cd94ff380"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.4 (2026-12-22)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
