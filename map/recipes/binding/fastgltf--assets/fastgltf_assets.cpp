// fastgltf's binding to the assets contract.
// SPDX-License-Identifier: MIT-0
#include "fastgltf_assets.h"

#include <cstring>
#include <type_traits>
#include <variant>
#include <vector>

#include "automap/assets.h"

namespace {

// sources::URI holds its URI directly in fastgltf 0.9 and in a box from 1.0.
template <typename T>
const fastgltf::URI& unboxed(const T& uri) {
    if constexpr (std::is_same_v<T, fastgltf::URI>) {
        return uri;
    } else {
        return *uri;
    }
}

} // namespace

fastgltf::Expected<fastgltf::Asset> am_fastgltf_load(const std::filesystem::path& path, fastgltf::Extensions extensions) {
    std::vector<std::byte> bytes;
    if (!am::assets::read("fastgltf", path.string().c_str(), bytes)) return fastgltf::Error::InvalidPath;
    auto data = fastgltf::GltfDataBuffer::FromBytes(bytes.data(), bytes.size());
    if (data.error() != fastgltf::Error::None) return data.error();
    fastgltf::Parser parser(extensions);
    // Without Options::LoadExternalBuffers fastgltf reads no file itself:
    // each external buffer is loaded below, through the interface.
    auto asset = parser.loadGltf(data.get(), path.parent_path(), fastgltf::Options::LoadGLBBuffers);
    if (asset.error() != fastgltf::Error::None) return asset;
    for (fastgltf::Buffer& buffer : asset->buffers) {
        auto* uri = std::get_if<fastgltf::sources::URI>(&buffer.data);
        if (uri == nullptr || !unboxed(uri->uri).isLocalPath()) continue;
        std::vector<std::byte> contents;
        if (!am::assets::read("fastgltf", (path.parent_path() / unboxed(uri->uri).fspath()).string().c_str(), contents) ||
            contents.size() < uri->fileByteOffset + buffer.byteLength) {
            return fastgltf::Error::MissingExternalBuffer;
        }
        fastgltf::sources::Array loaded{decltype(fastgltf::sources::Array::bytes)(buffer.byteLength), uri->mimeType};
        std::memcpy(loaded.bytes.data(), contents.data() + uri->fileByteOffset, buffer.byteLength);
        buffer.data = std::move(loaded);
    }
    return asset;
}
