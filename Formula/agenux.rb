class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.2.tar.gz"
  sha256 "4549cce3b280e450d9e96ca591292f875410e539f4a9335deb4445bb1ba63789"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.2"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "23c1ff62c2c9cb897cfb3d5b41e4e601c19a38017075094f3e532b0d58974284"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "7a6196ee053d4aab6cbaf899291957965bb4a9ea2af34d55543d2747322d5c7e"
    sha256 cellar: :any,                 x86_64_linux:  "b00bae3fa83b2fbffc38fb6841273def845c335872d98785b6d03db3a0f41ea5"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.2 (2026-12-19)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
