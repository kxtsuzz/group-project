// MCP 2025-11-25, stdio transport. Only protocol messages go to stdout.
#include "json.hpp"
#include "http_client.hpp"
#include <iostream>
#include <regex>
#include <set>
#include <stdexcept>
#include <string>
#include <vector>
using taskcloud::Json;
using std::string;
namespace {
constexpr auto version="2025-11-25";
struct Invalid {};
void require(bool ok){if(!ok)throw Invalid{};}
struct Tool {string name,description; std::vector<string> mandatory,optional; bool writes;};
const std::vector<Tool> tools{
 {"list_projects","List projects visible to the signed-in user.",{},{},false},
 {"list_boards","List the boards of one visible project.",{"project"},{},false},
 {"list_tasks","List active tasks on one board.",{"project","board"},{},false},
 {"get_task","Read a task on one board.",{"project","board","task"},{},false},
 {"create_task","Create after the user confirms. Do not automatically retry a write.",{"project","board","title","column","confirmed"},{"description","due","labels","assignees"},true},
 {"update_task","Change specified fields after user confirmation.",{"project","board","task","confirmed"},{"title","description","due","labels","assignees"},true},
 {"move_task","Move a task to a column on the same board after user confirmation.",{"project","board","task","column","confirmed"},{},true}
};
Json fieldType(const string& k){
 if(k=="confirmed")return {{"type","boolean"},{"const",true},{"description","Client has obtained user approval for this exact change."}};
 if(k=="project")return {{"type","string"},{"pattern","^[0-9a-f]{64}-[0-9]+$"},{"maxLength",80}};
 if(k=="board"||k=="task"||k=="column")return {{"type","integer"},{"minimum",k=="task"?1:0},{"maximum",2147483647}};
 if(k=="assignees"||k=="labels")return {{"type","array"},{"items",{{"type","string"}}}};
 return {{"type","string"}};
}
Json schema(const string& k){
 static const Json descriptions = {
  {"project","Project ID returned by list_projects."},
  {"board","Board ID from list_boards in the selected project."},
  {"task","Task ID from list_tasks on the selected board."},
  {"column","Destination column ID on the selected board."},
  {"title","Non-empty task title."},
  {"description","Task details. Send an empty string to clear them."},
  {"due","Due date in YYYY-MM-DD format. Send an empty string to clear it."},
  {"labels","Complete list of task labels. Send an empty array to clear them."},
  {"assignees","Complete list of project member IDs. Send an empty array to unassign everyone."}
 };
 Json field=fieldType(k);
 if(!field.contains("description"))field["description"]=descriptions.at(k);
 return field;
}
Json descriptor(const Tool& t){
 Json props=Json::object();
 for(const auto& k:t.mandatory)props[k]=schema(k);
 for(const auto& k:t.optional)props[k]=schema(k);
 return {{"name",t.name},{"description",t.description},{"inputSchema",{{"type","object"},{"properties",props},{"required",t.mandatory},{"additionalProperties",false}}},{"annotations",{{"readOnlyHint",!t.writes},{"openWorldHint",false}}}};
}
void validate(const Tool& t,const Json& a){
 require(a.is_object()); std::set<string> allowed(t.mandatory.begin(),t.mandatory.end());allowed.insert(t.optional.begin(),t.optional.end());
 for(auto& k:t.mandatory)require(a.contains(k));
 for(auto it=a.begin();it!=a.end();++it){const auto& k=it.key();const Json& v=it.value();require(allowed.count(k)!=0);
  if(k=="confirmed")require(v.is_boolean()&&v.get<bool>());
  else if(k=="project"){static const std::regex valid("^[0-9a-f]{64}-(0|[1-9][0-9]*)$");require(v.is_string()&&v.get_ref<const string&>().size()<=80&&std::regex_match(v.get_ref<const string&>(),valid));}
  else if(k=="board"||k=="task"||k=="column")require(v.is_number_integer()&&v>=((k=="task")?1:0)&&v<=2147483647);
  else if(k=="labels"||k=="assignees"){require(v.is_array());for(const auto& x:v)require(x.is_string());}
  else require(v.is_string());
 }
 if(t.name=="update_task")require(a.size()>t.mandatory.size());
}
Json call(const Tool& t,const Json& a){
 validate(t,a);string path="/api/v1/projects",method="GET";Json payload=Json::object();
 if(t.name=="list_projects"||t.name=="list_boards"){
  Json all=Json::parse(taskcloud::core_request("GET",path));
  if(t.name=="list_projects")return all;
  for(const auto& p:all.at("projects"))if(p.at("id")==a.at("project"))return Json{{"boards",p.at("boards")}};
  throw std::runtime_error("not available");
 }
 path+="/"+a.at("project").get<string>()+"/boards/"+a.at("board").dump()+"/tasks";
 if(a.contains("task"))path+="/"+a.at("task").dump();
 if(t.writes){
  method=t.name=="update_task"?"PATCH":"POST";if(t.name=="move_task")path+="/move";
  for(auto& k:{"title","description","due","labels","assignees","column"})if(a.contains(k))payload[k]=a.at(k);
 }
 return Json::parse(taskcloud::core_request(method,path,t.writes?payload.dump():string{}));
}
Json result(const Json& id,const Json& data){return {{"jsonrpc","2.0"},{"id",id},{"result",data}};}
Json error(const Json& id,int code,const string& msg){return {{"jsonrpc","2.0"},{"id",id},{"error",{{"code",code},{"message",msg}}}};}
Json dispatch(const Json& m,int& phase){
 if(!m.is_object()||!m.contains("jsonrpc")||m["jsonrpc"]!="2.0"||!m.contains("method")||!m["method"].is_string())return error(nullptr,-32600,"Invalid Request");
 const string method=m["method"];bool request=m.contains("id");Json id=request?m["id"]:Json(nullptr);
 if(request&&!id.is_string()&&!id.is_number_integer())return error(nullptr,-32600,"Invalid Request");
 if(!request){if(method=="notifications/initialized"&&phase==1)phase=2;return nullptr;}
 try{
  Json p=m.value("params",Json::object()); require(p.is_object());
  if(method=="initialize"){require(phase==0&&p.contains("protocolVersion")&&p["protocolVersion"].is_string()&&p.contains("capabilities")&&p["capabilities"].is_object()&&p.contains("clientInfo")&&p["clientInfo"].is_object());phase=1;
   return result(id,{{"protocolVersion",version},{"capabilities",{{"tools",Json::object()}}},{"serverInfo",{{"name","taskcloud"},{"version","0.1.0"}}}});
  }
  if(method=="ping")return result(id,Json::object());
  if(phase!=2)return error(id,-32002,"Server not initialized");
  if(method=="tools/list"){Json list=Json::array();for(const auto& t:tools)list.push_back(descriptor(t));return result(id,{{"tools",list}});}
  if(method=="tools/call"){
   require(p.contains("name")&&p["name"].is_string());
   for(const auto& t:tools)if(p["name"]==t.name){
    try{Json value=call(t,p.value("arguments",Json::object()));return result(id,{{"content",Json::array({{{"type","text"},{"text",value.dump()}}})},{"isError",false}});}
    catch(const Invalid&){throw;}
    catch(const std::exception&){return result(id,{{"content",Json::array({{{"type","text"},{"text","TaskCloud request did not complete. Check access and current state before retrying."}}})},{"isError",true}});}
   }
   return error(id,-32602,"Unknown tool");
  }
  return error(id,-32601,"Method not found");
 }catch(const Invalid&){return error(id,-32602,"Invalid params");}
 catch(const std::exception&){return error(id,-32603,"Internal error");}
}
}
int main(){
 int phase=0;string line;bool oversized=false;char c;
 while(std::cin.get(c)){
  if(c!='\n'){if(line.size()<256*1024)line.push_back(c);else oversized=true;continue;}
  Json reply;
  if(oversized)reply=error(nullptr,-32600,"Message too large");
  else try{reply=dispatch(Json::parse(line),phase);}catch(const std::exception&){reply=error(nullptr,-32700,"Parse error");}
  if(!reply.is_null())std::cout<<reply.dump()<<'\n'<<std::flush;
  line.clear();oversized=false;
 }
}
