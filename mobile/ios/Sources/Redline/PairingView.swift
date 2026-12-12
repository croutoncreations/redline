import SwiftUI
import AVFoundation

struct PairingView: View {
    @Bindable var model: AppModel
    @State private var scan = false
    @State private var code = ""
    @State private var paste = false
    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 28) {
                    Label {
                        Text("REDLINE")
                    } icon: {
                        Image("RedlineMark").resizable().renderingMode(.original).scaledToFit()
                            .frame(width: 42, height: 28).accessibilityHidden(true)
                    }.font(.headline.weight(.black)).tracking(3).foregroundStyle(Palette.red)
                        .padding(.top, 36)
                    VStack(alignment: .leading, spacing: 16) {
                        Text("Your Mac.\nWithin reach.").font(.system(.largeTitle, design: .rounded, weight: .bold))
                        Text("See your capacity, check the queue, and follow your agents from anywhere.").font(.title3).foregroundStyle(.secondary)
                    }
                    Panel {
                        VStack(alignment: .leading, spacing: 16) {
                            Label("Pair with your Mac", systemImage: "qrcode.viewfinder").font(.headline)
                            Text("Open Redline on your Mac, choose Pair a Device, then scan the code.").foregroundStyle(.secondary)
                            Button { scan = true } label: { Label("Scan pairing code", systemImage: "camera").frame(maxWidth: .infinity).padding(.vertical, 6) }
                                .buttonStyle(.borderedProminent).accessibilityIdentifier("scan-pairing")
                            DisclosureGroup("Paste a pairing code", isExpanded: $paste) {
                                VStack(spacing: 12) {
                                    SecureField("Pairing URL", text: $code).textContentType(.none).textInputAutocapitalization(.never)
                                        .autocorrectionDisabled().padding(12).background(Palette.background, in: RoundedRectangle(cornerRadius: 10))
                                        .accessibilityIdentifier("pairing-code")
                                    Button("Pair this device") { Task { await model.pair(code) } }.disabled(code.isEmpty || model.pairingBusy)
                                        .accessibilityIdentifier("submit-pairing")
                                }.padding(.top, 12)
                            }.font(.subheadline)
                        }
                    }
                    if model.pairingBusy { ProgressView("Connecting securely…").frame(maxWidth: .infinity) }
                    if let error = model.pairingError { Text(error).foregroundStyle(Palette.amber).font(.subheadline).accessibilityIdentifier("pairing-error") }
                    VStack(alignment: .leading, spacing: 12) {
                        Button { model.enterDemo() } label: { Label("Explore demo", systemImage: "play.circle").font(.headline) }
                            .accessibilityIdentifier("explore-demo")
                        Text("Try synthetic accounts and simulated jobs. No Mac or account needed.").font(.subheadline).foregroundStyle(.secondary)
                        if model.demoEndpoint != nil {
                            Button("Connect to hosted demo") { Task { await model.startHostedDemo() } }
                                .accessibilityIdentifier("hosted-demo")
                        }
                    }
                    Label("Direct over Tailscale, or end-to-end encrypted through the relay.", systemImage: "lock.shield")
                        .font(.caption).foregroundStyle(.secondary)
                    PrivacyPolicyLink()
                }.padding(24).frame(maxWidth: 560)
            }
            .frame(maxWidth: .infinity).background(Palette.background)
            .disabled(model.pairingBusy)
            .sheet(isPresented: $scan) {
                ScannerSheet { raw in
                    scan = false
                    Task { await model.pair(raw) }
                }
            }
        }
    }
}

private struct ScannerSheet: View {
    let onScan: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var authorized = false
    @State private var checked = false
    var body: some View {
        NavigationStack {
            Group {
                if authorized { QRScanner(onScan: onScan).ignoresSafeArea(edges: .bottom) }
                else if checked {
                    ContentUnavailableView {
                        Label("Camera access needed", systemImage: "camera")
                    } description: { Text("Allow camera access in Settings, or paste the pairing code instead.") }
                    actions: { Button("Open Settings") { if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) } } }
                } else { ProgressView() }
            }
            .navigationTitle("Scan pairing code").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
            .task {
                authorized = await AVCaptureDevice.requestAccess(for: .video)
                checked = true
            }
        }
    }
}

private struct QRScanner: UIViewControllerRepresentable {
    let onScan: (String) -> Void
    func makeUIViewController(context: Context) -> QRScannerController { QRScannerController(onScan: onScan) }
    func updateUIViewController(_ controller: QRScannerController, context: Context) {}
}

private final class CaptureSession: @unchecked Sendable {
    let session = AVCaptureSession()
    let queue = DispatchQueue(label: "redline.camera")
    func start() { queue.async { if !self.session.isRunning { self.session.startRunning() } } }
    func stop() { queue.async { if self.session.isRunning { self.session.stopRunning() } } }
}

private final class QRScannerController: UIViewController, @preconcurrency AVCaptureMetadataOutputObjectsDelegate {
    let onScan: (String) -> Void
    private let capture = CaptureSession()
    private var preview: AVCaptureVideoPreviewLayer?
    private var scanned = false
    init(onScan: @escaping (String) -> Void) { self.onScan = onScan; super.init(nibName: nil, bundle: nil) }
    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }
    override func viewDidLoad() {
        super.viewDidLoad()
        guard let device = AVCaptureDevice.default(for: .video), let input = try? AVCaptureDeviceInput(device: device),
              capture.session.canAddInput(input) else {
            let label = UILabel(); label.text = "Camera unavailable. Paste the pairing code instead."
            label.numberOfLines = 0; label.textAlignment = .center; label.frame = view.bounds; label.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            view.addSubview(label); return
        }
        capture.session.addInput(input)
        let output = AVCaptureMetadataOutput()
        guard capture.session.canAddOutput(output) else { return }
        capture.session.addOutput(output)
        output.setMetadataObjectsDelegate(self, queue: .main); output.metadataObjectTypes = [.qr]
        let preview = AVCaptureVideoPreviewLayer(session: capture.session)
        preview.videoGravity = .resizeAspectFill; view.layer.addSublayer(preview); self.preview = preview
        capture.start()
    }
    override func viewDidLayoutSubviews() { super.viewDidLayoutSubviews(); preview?.frame = view.bounds }
    override func viewDidDisappear(_ animated: Bool) { super.viewDidDisappear(animated); capture.stop() }
    func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput objects: [AVMetadataObject], from connection: AVCaptureConnection) {
        guard !scanned, let code = objects.first as? AVMetadataMachineReadableCodeObject, let raw = code.stringValue else { return }
        scanned = true; capture.stop(); onScan(raw)
    }
}
