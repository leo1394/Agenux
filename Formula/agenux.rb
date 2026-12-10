class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v0.1.3.tar.gz"
  sha256 "c6cbc327f83de1002664a60e94f665f09dace123a1fd73d3b93105b75cd03e00"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/v0.1.3"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "f3c08f54785cff4f0148fff363447661efe52da2251cda45395d6ef2cd8948cb"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "4e88330d1987666197aac53b1d90f27d4ec25eef00a3b91e2b267aba51cd92e8"
    sha256 cellar: :any,                 x86_64_linux:  "5e1c6a87ce069289c383dfeab054d5dc6792ab68ca639844643f832d3c080744"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 0.1.4 (2026-12-10)"
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux --version")
    assert_equal "#{expected}\n#{homepage}\n", shell_output("#{bin}/agenux version")
    assert_match "runtime install", shell_output("#{bin}/agenux --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
