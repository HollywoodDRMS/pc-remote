import PhotosUI
import QuickLook
import SwiftUI
import UniformTypeIdentifiers

struct RemoteFile: Identifiable, Equatable {
    let name: String, folder: Bool, size: Int64, changed: Date
    var id: String { name }

    init?(_ m: Message) {
        guard let n = m["name"] as? String else { return nil }
        name = n
        folder = m["dir"] as? Bool ?? false
        size = (m["size"] as? NSNumber)?.int64Value ?? 0
        changed = Date(timeIntervalSince1970: (m["mod"] as? NSNumber)?.doubleValue ?? 0)
    }
}

/// A photo or video picked from the library, copied somewhere we can read it.
struct PickedFile: Transferable {
    let url: URL
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .movie) { try copy($0) }
        FileRepresentation(importedContentType: .image) { try copy($0) }
        FileRepresentation(importedContentType: .item) { try copy($0) }
    }

    private static func copy(_ got: ReceivedTransferredFile) throws -> PickedFile {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let to = dir.appendingPathComponent(got.file.lastPathComponent)
        try FileManager.default.copyItem(at: got.file, to: to)
        return PickedFile(url: to)
    }
}

/// Moves files one at a time over its own connection, so the live screen never
/// has to wait for them.
@MainActor
final class FileMover: ObservableObject {
    struct Job: Equatable { var name: String; var part: Double; var sending: Bool }

    @Published var places: [String] = []
    @Published var items: [RemoteFile] = []
    @Published var hidden = 0
    @Published var loading = true
    @Published var problem: String?
    @Published var job: Job?
    @Published var sent: String?

    private let pc: PC
    private var wire: Wire?
    private var busy = false

    init(pc: PC) { self.pc = pc }

    /// One thing at a time: the PC answers requests in order.
    private func turn<T>(_ work: (Wire) async throws -> T) async throws -> T {
        while busy { try await Task.sleep(for: .milliseconds(40)) }
        busy = true
        defer { busy = false }
        if wire == nil { wire = try await pc.connect(as: "files").wire }
        guard let w = wire else { throw Trouble("Can't reach your PC") }
        do {
            return try await work(w)
        } catch let e as Said {
            throw Trouble(e.message) // the PC said no, but the connection is fine
        } catch {
            w.close()
            wire = nil
            throw error
        }
    }

    private struct Said: Error { let message: String }

    private func answer(_ w: Wire, _ want: String) async throws -> Message {
        let m = try await w.readMessage()
        if m["t"] as? String == "error" { throw Said(message: m["msg"] as? String ?? "That didn't work") }
        guard m["t"] as? String == want else { throw Trouble("Your PC sent something unexpected") }
        return m
    }

    func open(_ place: String, _ path: [String]) async {
        loading = true
        problem = nil
        do {
            let m = try await turn { w -> Message in
                if self.places.isEmpty {
                    w.send(["t": "places"])
                    self.places = try await self.answer(w, "places")["names"] as? [String] ?? []
                }
                w.send(["t": "list", "root": place, "path": path.joined(separator: "/")])
                return try await self.answer(w, "list")
            }
            guard !Task.isCancelled else { return }
            items = (m["items"] as? [Message] ?? []).compactMap(RemoteFile.init)
            hidden = m["more"] as? Int ?? 0
        } catch {
            guard !Task.isCancelled else { return }
            items = []
            problem = error.localizedDescription
        }
        loading = false
    }

    /// Copies a file from the PC into this app's folder.
    func get(_ f: RemoteFile, place: String, path: [String]) async -> URL? {
        problem = nil
        sent = nil
        job = Job(name: f.name, part: 0, sending: false)
        defer { job = nil }
        let docs = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
        let part = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: part) }
        do {
            return try await turn { w in
                w.send(["t": "get", "root": place, "path": (path + [f.name]).joined(separator: "/")])
                let m = try await self.answer(w, "file")
                let size = (m["size"] as? NSNumber)?.int64Value ?? 0
                FileManager.default.createFile(atPath: part.path, contents: nil)
                let h = try FileHandle(forWritingTo: part)
                defer { try? h.close() }
                var got: Int64 = 0
                while true {
                    let (kind, body) = try await w.read()
                    if kind == Wire.Kind.chunk {
                        try h.write(contentsOf: body)
                        got += Int64(body.count)
                        self.job?.part = Double(got) / Double(max(size, 1))
                    } else {
                        break
                    }
                }
                guard got == size else { throw Said(message: "The file changed while it was being copied. Try again.") }
                try h.close()
                let to = Self.free(docs, f.name.replacingOccurrences(of: "/", with: "_"))
                try FileManager.default.moveItem(at: part, to: to)
                return to
            }
        } catch {
            problem = error.localizedDescription
            return nil
        }
    }

    private static func free(_ dir: URL, _ name: String) -> URL {
        let u = dir.appendingPathComponent(name)
        let stem = u.deletingPathExtension().lastPathComponent, ext = u.pathExtension
        var n = 2, out = u
        while FileManager.default.fileExists(atPath: out.path) {
            out = dir.appendingPathComponent(ext.isEmpty ? "\(stem) (\(n))" : "\(stem) (\(n)).\(ext)")
            n += 1
        }
        return out
    }

    func send(_ urls: [URL]) async {
        problem = nil
        sent = nil
        var ok: [String] = []
        for u in urls {
            let scoped = u.startAccessingSecurityScopedResource()
            defer { if scoped { u.stopAccessingSecurityScopedResource() } }
            job = Job(name: u.lastPathComponent, part: 0, sending: true)
            do {
                let h = try FileHandle(forReadingFrom: u)
                defer { try? h.close() }
                let size = try h.seekToEnd()
                try h.seek(toOffset: 0)
                let name = try await turn { w -> String in
                    w.send(["t": "put", "name": u.lastPathComponent, "size": size])
                    _ = try await self.answer(w, "go")
                    var done: UInt64 = 0
                    while done < size {
                        guard let d = try h.read(upToCount: 256 << 10), !d.isEmpty else { throw Trouble("Couldn't read \(u.lastPathComponent)") }
                        try await w.push(Wire.Kind.chunk, d)
                        done += UInt64(d.count)
                        self.job?.part = Double(done) / Double(max(size, 1))
                    }
                    return try await self.answer(w, "saved")["name"] as? String ?? u.lastPathComponent
                }
                ok.append(name)
            } catch {
                problem = "\(u.lastPathComponent): \(error.localizedDescription)"
                break
            }
        }
        job = nil
        if !ok.isEmpty { sent = (ok.count == 1 ? "\(ok[0]) is" : "\(ok.count) files are") + " on your PC, in Downloads, PC Remote" }
    }

    func close() {
        wire?.close()
        wire = nil
    }
}

struct FilesView: View {
    @StateObject private var mover: FileMover
    @Environment(\.dismiss) private var dismiss
    @State private var place = "Downloads"
    @State private var path: [String] = []
    @State private var photos: [PhotosPickerItem] = []
    @State private var pickPhotos = false
    @State private var pickFiles = false
    @State private var preview: URL?

    init(pc: PC) { _mover = StateObject(wrappedValue: FileMover(pc: pc)) }

    var body: some View {
        NavigationStack {
            List {
                if let j = mover.job {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("\(j.sending ? "Sending" : "Getting") \(j.name)").lineLimit(1)
                        ProgressView(value: min(j.part, 1)).tint(Theme.amber)
                    }
                    .listRowBackground(Theme.panel)
                }
                if let s = mover.sent { Text(s).foregroundStyle(Theme.live).listRowBackground(Theme.panel).accessibilityIdentifier("sent") }
                if let p = mover.problem { Text(p).foregroundStyle(Theme.bad).listRowBackground(Theme.panel) }
                Section {
                    if !path.isEmpty {
                        Button { path.removeLast() } label: { Label("Back to \(path.dropLast().last ?? place)", systemImage: "arrow.turn.up.left") }
                            .listRowBackground(Theme.panel)
                    }
                    if mover.loading {
                        ProgressView().frame(maxWidth: .infinity).listRowBackground(Theme.panel)
                    } else if mover.items.isEmpty && mover.problem == nil {
                        Text("Nothing in this folder").foregroundStyle(Theme.soft).listRowBackground(Theme.panel)
                    }
                    ForEach(mover.items) { f in row(f).listRowBackground(Theme.panel) }
                } header: {
                    Text(path.last ?? place)
                } footer: {
                    if mover.hidden > 0 { Text("\(mover.hidden) more aren't shown") }
                }
            }
            .scrollContentBackground(.hidden)
            .background(Theme.bg)
            .navigationTitle("Files")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Button { pickPhotos = true } label: { Label("Photos and videos", systemImage: "photo") }
                        Button { pickFiles = true } label: { Label("Files", systemImage: "doc") }
                    } label: { Text("Send to PC") }
                        .disabled(mover.job != nil)
                }
                ToolbarItem(placement: .bottomBar) {
                    Picker("Folder", selection: $place) {
                        ForEach(mover.places.isEmpty ? [place] : mover.places, id: \.self) { Text($0).tag($0) }
                    }
                }
            }
        }
        .task(id: "\(place)/\(path.joined(separator: "/"))") { await mover.open(place, path) }
        .onChange(of: place) { path = [] }
        #if DEBUG
        .task {
            // For the test: the photo and file pickers belong to iOS, which a robot can't reliably use.
            guard Link.demo, ProcessInfo.processInfo.environment["PCREMOTE_SEND"] != nil else { return }
            let u = FileManager.default.temporaryDirectory.appendingPathComponent("From my phone.bin")
            try? Data((0..<700_000).map { UInt8(truncatingIfNeeded: $0) }).write(to: u)
            await mover.send([u])
            await mover.refresh(place, path)
        }
        #endif
        .photosPicker(isPresented: $pickPhotos, selection: $photos, maxSelectionCount: 50, matching: .any(of: [.images, .videos]), preferredItemEncoding: .current)
        .onChange(of: photos) { _, picked in
            guard !picked.isEmpty else { return }
            photos = []
            Task {
                var urls: [URL] = []
                var missed = 0
                for p in picked {
                    if let f = try? await p.loadTransferable(type: PickedFile.self) { urls.append(f.url) } else { missed += 1 }
                }
                await mover.send(urls)
                if missed > 0, mover.problem == nil { mover.problem = "\(missed) couldn't be opened. They may still be downloading from iCloud." }
                urls.forEach { try? FileManager.default.removeItem(at: $0.deletingLastPathComponent()) }
                await mover.refresh(place, path)
            }
        }
        .fileImporter(isPresented: $pickFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { r in
            guard case .success(let urls) = r else { return }
            Task { await mover.send(urls); await mover.refresh(place, path) }
        }
        .quickLookPreview($preview)
        .onDisappear { mover.close() }
    }

    private func row(_ f: RemoteFile) -> some View {
        Button {
            if f.folder {
                path.append(f.name)
            } else {
                Task { preview = await mover.get(f, place: place, path: path) }
            }
        } label: {
            HStack(spacing: 12) {
                Image(systemName: f.folder ? "folder" : "doc").foregroundStyle(f.folder ? Theme.amber : Theme.soft).frame(width: 24)
                VStack(alignment: .leading, spacing: 2) {
                    Text(f.name).foregroundStyle(Theme.text).lineLimit(2)
                    if !f.folder {
                        Text("\(ByteCountFormatter.string(fromByteCount: f.size, countStyle: .file)), \(f.changed.formatted(date: .abbreviated, time: .shortened))")
                            .font(.footnote).foregroundStyle(Theme.soft)
                    }
                }
                Spacer(minLength: 0)
                Image(systemName: f.folder ? "chevron.right" : "arrow.down.circle").font(.footnote).foregroundStyle(Theme.soft)
            }
        }
        .disabled(mover.job != nil)
        .accessibilityHint(f.folder ? "Opens the folder" : "Copies it to your iPhone")
    }
}

extension FileMover {
    /// Reloads the list without wiping the message about what was just sent.
    func refresh(_ place: String, _ path: [String]) async {
        let p = problem
        await open(place, path)
        if problem == nil { problem = p }
    }
}
