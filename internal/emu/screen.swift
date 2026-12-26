import AppKit
import Vision

let image = NSImage(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))!
let pixels = image.cgImage(forProposedRect: nil, context: nil, hints: nil)!
let request = VNRecognizeTextRequest()
request.recognitionLanguages = ["en-US"]
request.recognitionLevel = .accurate
request.usesLanguageCorrection = false
try VNImageRequestHandler(cgImage: pixels).perform([request])
var texts: [[String: Any]] = []
for result in request.results ?? [] {
    guard let best = result.topCandidates(1).first else { continue }
    let box = result.boundingBox
    texts.append([
        "text": best.string,
        "x": Int(box.midX * Double(pixels.width)),
        "y": Int((1 - box.midY) * Double(pixels.height)),
    ])
}
FileHandle.standardOutput.write(try JSONSerialization.data(withJSONObject: texts))
