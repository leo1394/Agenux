class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v1.0.6.tar.gz"
  sha256 "dee7619247029cb358f7cb3a183e3b21a39069e43e5388b2508917876befd96e"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v1.0.6"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "4e27f13c59993ba23242a3bfb227397be9c534ff0ef635dbb69ce1f2cb685c29"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "566f08387158a7ed3cc5d62040d636caf376ac857540df04c6251ee27390a9b3"
    sha256 cellar: :any,                 x86_64_linux:  "6d030756e72d43b55c66a1eb0b25afb2723a2392b16d347dad8700965ffc880a"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.6 (2026-12-22)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "macOS", shell_output("#{bin}/agenux upgrade --help")
    assert_match "agenux consumer init", shell_output("#{bin}/agenux --help")
    assert_match "agenux consumer bind", shell_output("#{bin}/agenux consumer bind --help")
    assert_match "agenux consumer refresh", shell_output("#{bin}/agenux consumer refresh --help")
    assert_match "runtime install", shell_output("#{bin}/agenux runtime --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
