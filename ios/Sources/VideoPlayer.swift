import AVFoundation
import UIKit

/// Turns the PC's video into a picture on screen, with nothing queued up.
final class VideoPlayer: @unchecked Sendable {
    let layer = AVSampleBufferDisplayLayer()
    private let renderer: AVSampleBufferVideoRenderer
    private var format: CMVideoFormatDescription?
    private var needsKey = true

    init() {
        layer.videoGravity = .resize
        layer.backgroundColor = UIColor.black.cgColor
        renderer = layer.sampleBufferRenderer
    }

    /// `data` is an avcC record: the settings a decoder needs first.
    func setUp(_ data: Data) {
        let b = [UInt8](data)
        guard b.count > 6 else { return }
        var sets: [[UInt8]] = []
        var i = 5
        for _ in 0..<2 { // the SPS list, then the PPS list
            guard i < b.count else { return }
            let n = Int(b[i] & 0x1f)
            i += 1
            for _ in 0..<n {
                guard i + 2 <= b.count else { return }
                let len = Int(b[i]) << 8 | Int(b[i + 1])
                i += 2
                guard len > 0, i + len <= b.count else { return }
                sets.append(Array(b[i..<i + len]))
                i += len
            }
        }
        guard sets.count >= 2 else { return }
        let keep = sets.map { s -> UnsafeMutablePointer<UInt8> in
            let p = UnsafeMutablePointer<UInt8>.allocate(capacity: s.count)
            p.initialize(from: s, count: s.count)
            return p
        }
        defer { keep.forEach { $0.deallocate() } }
        var out: CMFormatDescription?
        let status = CMVideoFormatDescriptionCreateFromH264ParameterSets(
            allocator: kCFAllocatorDefault, parameterSetCount: sets.count,
            parameterSetPointers: keep.map { UnsafePointer($0) }, parameterSetSizes: sets.map(\.count),
            nalUnitHeaderLength: 4, formatDescriptionOut: &out)
        if status == noErr {
            format = out
            needsKey = true
        }
    }

    /// Shows one picture. Returns false if the decoder got stuck and needs the
    /// video to start over.
    func show(_ data: Data, key: Bool) -> Bool {
        if renderer.status == .failed || renderer.requiresFlushToResumeDecoding {
            renderer.flush()
            needsKey = true
            if !key { return false }
        }
        guard let format, key || !needsKey else { return true }
        var block: CMBlockBuffer?
        guard CMBlockBufferCreateWithMemoryBlock(
            allocator: kCFAllocatorDefault, memoryBlock: nil, blockLength: data.count, blockAllocator: kCFAllocatorDefault,
            customBlockSource: nil, offsetToData: 0, dataLength: data.count, flags: kCMBlockBufferAssureMemoryNowFlag,
            blockBufferOut: &block) == noErr, let block else { return true }
        let copied = data.withUnsafeBytes { p in
            CMBlockBufferReplaceDataBytes(with: p.baseAddress!, blockBuffer: block, offsetIntoDestination: 0, dataLength: data.count)
        }
        guard copied == noErr else { return true }
        var sample: CMSampleBuffer?
        var size = data.count
        var timing = CMSampleTimingInfo(duration: .invalid, presentationTimeStamp: CMClockGetTime(CMClockGetHostTimeClock()), decodeTimeStamp: .invalid)
        guard CMSampleBufferCreateReady(
            allocator: kCFAllocatorDefault, dataBuffer: block, formatDescription: format, sampleCount: 1,
            sampleTimingEntryCount: 1, sampleTimingArray: &timing, sampleSizeEntryCount: 1, sampleSizeArray: &size,
            sampleBufferOut: &sample) == noErr, let sample else { return true }
        if let list = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: true), CFArrayGetCount(list) > 0 {
            let d = unsafeBitCast(CFArrayGetValueAtIndex(list, 0), to: CFMutableDictionary.self)
            CFDictionarySetValue(d, Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(),
                                 Unmanaged.passUnretained(kCFBooleanTrue).toOpaque())
        }
        needsKey = false
        renderer.enqueue(sample)
        return true
    }

    /// The picture on screen right now, kept for the home screen.
    func snapshot() -> UIImage? {
        guard #available(iOS 17.4, *), let px = renderer.copyDisplayedPixelBuffer() else { return nil }
        let im = CIImage(cvPixelBuffer: px)
        let k = min(1, 1000 / max(im.extent.width, 1))
        let small = im.transformed(by: CGAffineTransform(scaleX: k, y: k))
        guard let cg = CIContext().createCGImage(small, from: small.extent) else { return nil }
        return UIImage(cgImage: cg)
    }
}
