class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.3.tar.gz"
  sha256 "b820e24f2db2ba7657d78c3f16d5a0081bfa26e8ca091e56537d2dd7b1e9e119"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.3"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "7d12d795306772de95e1e0816439b1a981627ade0064d90955d0b0572cbdf2ad"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "1645eb5c60d0b860609ef56fdbb1dcda7388f0b98ba60abd2d75cfff335aaf95"
    sha256 cellar: :any,                 x86_64_linux:  "b5c4b31efd6501e5cdbe849c7d8d215d05497055ba048086c044f49dcd950a06"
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
