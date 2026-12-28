import AppKit

enum ProviderArtwork {
    static func image(for provider: String, template: Bool, size: CGFloat) -> NSImage {
        if provider.lowercased() == "cursor" {
            return monogram("C", provider: provider, size: size)
        }
        if provider.lowercased() == "grok" {
            // Same template geometry as Android's ic_provider_grok.xml.
            let svg = #"<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 1024 1024"><path d="M 395.479 633.828 L 735.91 381.105 C 752.599 368.715 776.454 373.548 784.406 392.792 C 826.26 494.285 807.561 616.253 724.288 699.996 C 641.016 783.739 525.151 802.104 419.247 760.277 L 303.556 814.143 C 469.49 928.202 670.987 899.995 796.901 773.282 C 896.776 672.843 927.708 535.937 898.785 412.476 L 899.047 412.739 C 857.105 231.37 909.358 158.874 1016.4 10.6326 C 1018.93 7.11771 1021.47 3.60279 1024 0 L 883.144 141.651 V 141.212 L 395.392 633.916"/><path d="M 325.226 695.251 C 206.128 580.84 226.662 403.776 328.285 301.668 C 403.431 226.097 526.549 195.254 634.026 240.596 L 749.454 186.994 C 728.657 171.88 702.007 155.623 671.424 144.2 C 533.19 86.9942 367.693 115.465 255.323 228.382 C 147.234 337.081 113.244 504.215 171.613 646.833 C 215.216 753.423 143.739 828.818 71.7385 904.916 C 46.2237 931.893 20.6216 958.87 0 987.429 L 325.139 695.339"/></svg>"#
            if let image = NSImage(data: Data(svg.utf8)) {
                return configured(image, provider: provider, template: true, size: size)
            }
            return monogram("G", provider: provider, size: size)
        }
        if provider.lowercased() == "muse" {
            return monogram("M", provider: provider, size: size)
        }
        if provider.lowercased() == "duet" {
            return monogram("D", provider: provider, size: size)
        }
        // No Google artwork is bundled; Antigravity gets a monogram too.
        if provider.lowercased() == "antigravity" {
            return monogram("A", provider: provider, size: size)
        }
        // A neutral dollar tile: no OpenAI trademark artwork for API credits.
        if provider.lowercased() == "openai-api-credits" {
            return monogram("$", provider: provider, size: size)
        }
        // Claude API credits wear the Claude artwork.
        if provider.lowercased() != "claude" && provider.lowercased() != "anthropic-api-credits",
           let data = Data(base64Encoded: chatGPTTemplatePNG),
           let source = NSImage(data: data),
           let image = source.copy() as? NSImage {
            return configured(image, provider: provider, template: template, size: size)
        }

        let resource = "claude"
        let developmentURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .appending(path: "Resources/\(resource).svg")
        let url = Bundle.main.url(forResource: resource, withExtension: "svg") ?? developmentURL
        guard let source = NSImage(contentsOf: url),
              let image = source.copy() as? NSImage else {
            return NSImage(systemSymbolName: "questionmark.circle", accessibilityDescription: provider) ?? NSImage()
        }
        return configured(image, provider: provider, template: template, size: size)
    }

    /// A template monogram for providers with no bundled artwork. Cursor's
    /// mark is not redistributable, and the ChatGPT glyph would mislabel it.
    private static func monogram(_ letter: String, provider: String, size: CGFloat) -> NSImage {
        let image = NSImage(size: NSSize(width: size, height: size), flipped: false) { rect in
            let inset = rect.insetBy(dx: 0.5, dy: 0.5)
            let path = NSBezierPath(roundedRect: inset, xRadius: size * 0.22, yRadius: size * 0.22)
            NSColor.black.setStroke()
            path.lineWidth = max(1, size / 14)
            path.stroke()
            let font = NSFont.systemFont(ofSize: size * 0.62, weight: .bold)
            let text = NSAttributedString(string: letter, attributes: [.font: font, .foregroundColor: NSColor.black])
            let bounds = text.size()
            text.draw(at: NSPoint(x: rect.midX - bounds.width / 2, y: rect.midY - bounds.height / 2))
            return true
        }
        image.isTemplate = true
        image.accessibilityDescription = provider
        return image
    }

    private static func configured(
        _ image: NSImage,
        provider: String,
        template: Bool,
        size: CGFloat
    ) -> NSImage {
        image.size = NSSize(width: size, height: size)
        image.isTemplate = template
        image.accessibilityDescription = provider
        return image
    }

    // OpenAI's 36 px @2x monochrome ChatGPT menu-bar template artwork.
    private static let chatGPTTemplatePNG = """
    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
    """
}
