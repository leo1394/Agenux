class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v0.1.7.tar.gz"
  sha256 "1c2e795786996b8995c17d931b4f1d60073894038c67b87b5af1a9a4e6c7d3c7"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v0.1.7"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "8a6fa4dc72f7a54adf222a72cf2bccf0b53a698e02c53de72fdfd455f9b07e03"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "cae462acc94faeeaaba3179f30bf74d6d88c5e46c3f5f347af0466c5ff048955"
    sha256 cellar: :any,                 x86_64_linux:  "1b7d17bc3f3eca1bb2c5470b17a6b21168e4731ca2d6975076be78f8ff55c182"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.0 (2026-12-19)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
