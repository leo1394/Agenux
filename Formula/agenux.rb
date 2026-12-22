class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/f4824d711ee01a5824f736b4d9d8101e27aa0803.tar.gz"
  version "1.0.8"
  sha256 "aef27c3ec3dbb16d04162cd7e350cb07819e19a10e9f9f98f265d26e62258d8a"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.8 (2026-12-22)"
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
