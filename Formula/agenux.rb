class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/bce076ce4fe646639a7ee1f16754602eeb2e8201.tar.gz"
  version "1.0.9"
  sha256 "b21bf19f786b397b44e6b9bd1ee2981c48833bb7392b1cd3c629cab085e850ae"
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
    expected = build.head? ? "agenux version dev (development build)" : "agenux version 1.0.9 (2026-12-23)"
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
