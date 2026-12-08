import Foundation
import Security
import RedlineMobileKit

struct KeychainPairingStore {
    private let service: String
    init(service: String = "com.croutoncreations.redline.mobile.pairing") { self.service = service }
    private var query: [String: Any] {
        var query: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: service,
         kSecAttrAccount as String: "paired-desktop",
         kSecAttrSynchronizable as String: false]
        if let group = Bundle.main.object(forInfoDictionaryKey: "RedlineSharedKeychainGroup") as? String,
           !group.isEmpty, !group.contains("$(") { query[kSecAttrAccessGroup as String] = group }
        return query
    }
    func load() throws -> PairingConfiguration? {
        var query = query
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = result as? Data else { throw StorageError(status: status) }
        let configuration = try JSONDecoder().decode(PairingConfiguration.self, from: data)
        guard !configuration.token.isEmpty else { throw StorageError(status: errSecDecode) }
        return configuration
    }
    func save(_ configuration: PairingConfiguration) throws {
        let attributes: [String: Any] = [
            kSecValueData as String: try JSONEncoder().encode(configuration),
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
        let status = SecItemUpdate(query as CFDictionary, attributes as CFDictionary)
        if status == errSecItemNotFound {
            let status = SecItemAdd(query.merging(attributes) { _, new in new } as CFDictionary, nil)
            guard status == errSecSuccess else { throw StorageError(status: status) }
        } else if status != errSecSuccess { throw StorageError(status: status) }
    }
    func clear() throws {
        let status = SecItemDelete(query as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw StorageError(status: status) }
    }
    struct StorageError: LocalizedError {
        let status: OSStatus
        var errorDescription: String? { "Secure pairing storage is unavailable. Unlock this device and try again." }
    }
}
