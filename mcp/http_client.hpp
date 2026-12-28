#pragma once
#include <string>
namespace taskcloud {
// Only tool-selected relative /api/v1/projects paths are allowed. No credentials in args or results.
std::string core_request(const std::string& method, const std::string& relative_path,
                         const std::string& json_body = {});
}