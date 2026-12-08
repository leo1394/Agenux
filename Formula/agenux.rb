class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v0.1.2.tar.gz"
  sha256 "7c06047465a5720b3f75441a07abe84af4de03ca441abca8b6ab0097295be065"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/homebrew-Agenux/releases/download/agenux-0.1.2"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "87d484205394b733cff11b94e9119eab785098318f167c69c94b36ce7cc3a856"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "37083480a9d333d9ca2aea268d447309e4be14256cdf08370ff7e646ab48ddbf"
    sha256 cellar: :any,                 x86_64_linux:  "1aa3ba81c9b872f3219519045c21969a0bc8814c3a4119273ae85a35db130cb6"
  end

  depends_on "go" => :build

  def install
    system "go", "build", *std_go_args, "./cmd/agenux"
    %w[agenux-exec agenux-install agenux-state-check].each do |program|
      system "go", "build", *std_go_args(output: bin/program), "./cmd/#{program}"
    end
    (libexec/"agenux").install "bridge.ts", "requirements.txt"
    doc.install "LICENSE", "NOTICE"
  end

  test do
    assert_match "agenux 0.1.2", shell_output("#{bin}/agenux --version")
    assert_match "runtime install", shell_output("#{bin}/agenux --help")
    assert_path_exists libexec/"agenux/requirements.txt"
    assert_predicate bin/"agenux-install", :executable?
  end
end
