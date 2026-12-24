class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.11.tar.gz"
  sha256 "091a032105cc0aa0cf096e6db54f5008d858dd9e9de8f97e240cf0d17400665a"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.11"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "5637ea6f17d4245c75cb8b8052d327b8a6b52a48626765f315fa8a987126c822"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "97e26daf446111b88cdf93c1507b2944b78a0584991389679fef4d0c7e983091"
    sha256 cellar: :any,                 x86_64_linux:  "f67dbb1b346310f0207724a91ff26e4b70b7ae1f2b021d87b992eebc1201c338"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.12 (2026-12-24)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "piEntryPresent", shell_output("#{bin}/agenux doctor")
    assert_match "macOS", shell_output("#{bin}/agenux upgrade --help")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "agenux consumer bind", shell_output("#{bin}/agenux consumer bind --help")
    assert_match "agenux consumer refresh", shell_output("#{bin}/agenux consumer refresh --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
