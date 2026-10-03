import json, os
P = os.path.expanduser("~/Documents/Repos/Python/lms")
OUT = os.path.expanduser("~/Documents/Repos/Go/lumina-go/internal/schema/doctypes/core")

ALL = ["read","write","create","delete","share","report","export","print","email","select"]
def perm(role, ptypes, level=0, if_owner=0):
    d = {"role": role, "permlevel": level}
    for p in ptypes: d[p] = 1
    if if_owner: d["if_owner"] = 1
    return d
def F(name, ft, options=None, **kw):
    d = {"fieldname": name, "fieldtype": ft, "label": name.replace("_"," ").title()}
    if options is not None: d["options"] = options
    for k, v in kw.items(): d[k] = v
    return d
def dt(name, fields, perms, **kw):
    d = {"doctype": "DocType", "name": name, "module": "Core", "fields": fields, "permissions": perms}
    d.update(kw)
    with open(os.path.join(OUT, name.lower().replace(" ", "_") + ".json"), "w") as f:
        json.dump(d, f, indent=1)

custom = [x for x in json.load(open(f"{P}/lms/fixtures/custom_field.json"))
          if x["fieldtype"] not in ("Section Break","Column Break","Tab Break")]
user_fields = [
    F("email","Data",reqd=1,unique=1), F("first_name","Data"), F("last_name","Data"),
    F("full_name","Data"), F("username","Data",unique=1), F("user_image","Attach Image"),
    F("enabled","Check",default="1"), F("user_type","Select","System User\nWebsite User",default="Website User"),
    F("language","Data"), F("time_zone","Data"), F("bio","Small Text"), F("last_login","Datetime"),
    F("onboarding_status","Small Text"), F("roles","Table","Has Role"),
]
for c in custom:
    f = F(c["fieldname"], c["fieldtype"], c.get("options"))
    if c.get("default") is not None: f["default"] = c["default"]
    user_fields.append(f)
dt("User", user_fields, [
    perm("System Manager", ALL), perm("System Manager", ["read","write"], 1),
    perm("Moderator", ["read","select","write","create"]),
    perm("Course Creator", ["read","select"]), perm("Batch Evaluator", ["read","select"]),
    perm("All", ["read","write"], if_owner=1),
], autoname="field:email", title_field="full_name", search_fields="full_name", show_title_field_in_link=1)
dt("Has Role", [F("role","Link","Role")], [], istable=1)
dt("Role", [F("role_name","Data",reqd=1,unique=1), F("desk_access","Check"), F("disabled","Check")],
   [perm("System Manager", ALL), perm("All", ["read","select"])], autoname="field:role_name")
dt("File", [F("file_name","Data"), F("file_url","Code"), F("is_private","Check"), F("file_size","Int"),
    F("content_hash","Data"), F("folder","Data"), F("attached_to_doctype","Data"),
    F("attached_to_name","Data"), F("attached_to_field","Data")],
   [perm("System Manager", ALL), perm("All", ["read","create"]), perm("All", ["write","delete"], if_owner=1)],
   autoname="hash")
dt("Notification Log", [F("subject","Text"), F("for_user","Link","User"), F("from_user","Link","User"),
    F("type","Select","Mention\nEnergy Point\nAssignment\nShare\nAlert"), F("document_type","Data"),
    F("document_name","Data"), F("email_content","Text Editor"), F("link","Data"), F("read","Check")],
   [perm("System Manager", ALL), perm("All", ["read","write","delete"])], autoname="hash")
dt("Website Settings", [F("app_name","Data"), F("app_logo","Attach Image"), F("banner_image","Attach Image"),
    F("footer_logo","Attach Image"), F("favicon","Attach Image")],
   [perm("System Manager", ALL), perm("Moderator", ["read","write"]), perm("All", ["read"])], issingle=1)
dt("System Settings", [F("language","Data",default="en"), F("time_zone","Data",default="Asia/Jakarta"),
    F("date_format","Select","dd-mm-yyyy\nmm-dd-yyyy\nyyyy-mm-dd\ndd/mm/yyyy\nmm/dd/yyyy\ndd.mm.yyyy",default="dd-mm-yyyy"),
    F("default_app","Data",default="lms"), F("max_signups_allowed_per_hour","Int",default="300")],
   [perm("System Manager", ALL)], issingle=1)
dt("Web Page", [F("title","Data",reqd=1), F("route","Data",unique=1), F("published","Check"),
    F("main_section","Text Editor")],
   [perm("System Manager", ALL), perm("Moderator", ALL), perm("All", ["read"])], autoname="hash",
   title_field="title", show_title_field_in_link=1)
print(len(os.listdir(OUT)))
