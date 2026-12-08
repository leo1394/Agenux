class Agenux < Formula
  desc "Manage remote agent sessions and tasks over SSH"
  homepage "https://github.com/leo1394/agenux"
  url "https://github.com/leo1394/agenux/archive/refs/tags/v0.1.1.tar.gz"
  sha256 "ba5153814f18c787fa9f04b696d4c51cb22c78668d46118240b2f4d5e0fe3c55"
  license "Apache-2.0"
  head "https://github.com/leo1394/agenux.git", branch: "master"

  bottle do
    root_url "https://github.com/leo1394/agenux/releases/download/agenux-0.1.1"
    sha256 cellar: :any_skip_relocation, arm64_tahoe:   "9233f91c6b3a2748c1a8abb58402ec2d3acc0ad0b52375c76f10662a022946fd"
    sha256 cellar: :any_skip_relocation, arm64_sequoia: "965d1d25abdbc1fefd11c4102fbb2cffdea51712fff6e7e5d581064e6da59830"
    sha256 cellar: :any,                 x86_64_linux:  "fe62b17bd609ced60708275d2f7bd2f5dfd24ce38905b20653d1d2ef235a0195"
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
