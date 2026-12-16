import SwiftUI

@main
struct PCRemoteApp: App {
    @StateObject private var link = Link.shared
    @State private var pc = Saved.load()
    @Environment(\.scenePhase) private var scene

    var body: some Scene {
        WindowGroup {
            Group {
                if let pc {
                    HomeView(pc: pc, link: link) {
                        Saved.store(nil)
                        LastLook.save(nil)
                        self.pc = nil
                    }
                } else {
                    SetupView(link: link) { new in
                        Saved.store(new)
                        pc = new
                    }
                }
            }
            .tint(Theme.amber)
            .foregroundStyle(Theme.text)
            .preferredColorScheme(.dark)
            .onAppear { link.start() }
            .onChange(of: scene) { _, now in if now == .active { link.wake() } }
        }
    }
}
