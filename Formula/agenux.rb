class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.1.tar.gz"
  sha256 "77efb456d3cbb9a43b73809209bbcf42db84e8102e0986347cdf32d70fe12510"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.1"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "0fa6fd3f8b877cf25a3973ba8304075cf1169109e10382eff9c8a5355d26fd4b"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "d91323abae6344f5af7de238d3c2b1d69352e00e437772d654ede42e780edea5"
    sha256 cellar: :any,                 x86_64_linux:  "87b20146553a5fd029382a26789a49ba634c3725d787ac42324f05db6e5faced"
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
