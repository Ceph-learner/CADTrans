// Built against the user's locally installed AutoCAD managed API. No Autodesk
// binaries are redistributed. Operates only on the active Core Console copy.
using System;
using System.IO;
using System.Collections.Generic;
using System.Globalization;
using System.Text;
using Autodesk.AutoCAD.DatabaseServices;
using Autodesk.AutoCAD.Runtime;
using Autodesk.AutoCAD.ApplicationServices.Core;
using Autodesk.AutoCAD.Geometry;
using System.Linq;

[assembly: CommandClass(typeof(CADTrans.TableBridge))]

namespace CADTrans {
 public sealed class TableBridge {
    static string Enc(string s) {return Convert.ToBase64String(Encoding.UTF8.GetBytes(s ?? ""));}
    static string Dec(string s) {return Encoding.UTF8.GetString(Convert.FromBase64String(s));}
    static string Num(double v) {return v.ToString("0.######", CultureInfo.InvariantCulture);}
    static string PathFrom(string name) {
        string p = Environment.GetEnvironmentVariable(name);
        if (String.IsNullOrEmpty(p)||!Path.IsPathRooted(p)) throw new InvalidOperationException("Missing job path.");
        return p;
    }
    static string Key(Table t,int r,int c) {return "T:"+t.Handle.ToString()+":"+(r+1)+":"+(c+1);}
    static string Reason(Cell c) {
        if(c.IsLinked==true)return "LINK";
        if(c.IsContentEditable==false)return "LOCK";
        if(c.Contents.Count!=1)return "COMPLEX";
        var v=c.Contents[0];
        if(v.HasFormula)return "FORMULA";
        if(!v.FieldId.IsNull)return "FIELD";
        if(!v.BlockTableRecordId.IsNull)return "BLOCK";
        if (!(v.Value is string))return "VALUE";
        string raw=c.TextString;
        if (raw.Contains("%<") || raw.StartsWith("="))return "FIELD";
        return "";
    }

    // Leave computed and structured values alone. Compare their signatures
    // on a fresh reopen. Field *display* can change with time or filename.
    static string Signature(Cell c,string reason) {
        if(c.Contents.Count==1){
            var v=c.Contents[0];
            if(v.HasFormula)return "="+v.Formula;
            if(!v.FieldId.IsNull)return "field:"+v.FieldId.Handle.ToString();
            if(!v.BlockTableRecordId.IsNull)return "block:"+v.BlockTableRecordId.Handle.ToString();
            if(reason=="VALUE"||reason=="LOCK")return c.TextString;
        }
        return "parts:"+c.Contents.Count;
    }
    [CommandMethod("CADTRCELLREAD",CommandFlags.NoHistory)]
    public static void Read(){
        var db=Application.DocumentManager.MdiActiveDocument.Database;
        string path=PathFrom("CADTRANS_TABLE_IO");
        var lines=new List<string>();
        var seen=new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        int count=0;
        using(Transaction tx=db.TransactionManager.StartOpenCloseTransaction()){
          foreach(string line in File.ReadLines(path)){
            if(!line.StartsWith("#TABLE\u0001",StringComparison.Ordinal))continue;
            string[] parts=line.Split('\u0001');
            if (parts.Length<2||!seen.Add(parts[1]))continue;
            try{
             ObjectId id=db.GetObjectId(false,new Handle(Int64.Parse(parts[1],NumberStyles.HexNumber)),0);
             var t=tx.GetObject(id,OpenMode.ForRead) as Table;
             if(t==null){lines.Add("SKIP\t"+parts[1]+"\tNOT_TABLE");continue;}
             count++;
             string owner=((BlockTableRecord)tx.GetObject(t.OwnerId,OpenMode.ForRead)).Name;
             for(int r=0;r<t.Rows.Count;r++)for(int c=0;c<t.Columns.Count;c++){
                try{
                 Cell cell=t.Cells[r,c];
                 if(cell.IsEmpty==true || cell.Contents.Count==0)continue;
                 string reason=Reason(cell);
                 if(reason!="") {lines.Add("SKIP\t"+Key(t,r,c)+"\t"+reason+"\t"+Enc(Signature(cell,reason)));continue;}
                 string raw=cell.TextString;
                 if (String.IsNullOrWhiteSpace(raw))continue;
                 lines.Add(String.Join("\t",new string[]{"CELL",Key(t,r,c),Enc(owner),Enc(t.Layer),Enc(raw),Num(cell.TextHeight??0)}));
                }catch(System.Exception ex){lines.Add("SKIP\t"+Key(t,r,c)+"\tCELL\t"+Enc(ex.Message));}
             }
            }catch(System.Exception ex){lines.Add("SKIP\t"+parts[1]+"\tTABLE\t"+Enc(ex.Message));}
          }
          tx.Commit();
        }
        lines.Add("END\t"+count);
        File.WriteAllLines(path+".cells",lines,new UTF8Encoding(false));
    }

    [CommandMethod("CADTRCELLWRITE",CommandFlags.NoHistory)]
    public static void Write(){
        var db=Application.DocumentManager.MdiActiveDocument.Database;
        string path=PathFrom("CADTRANS_TABLE_IO");
        var log=new List<string>();
        var groups=File.ReadAllLines(path).Where(x=>x.Length>0).Select(x=>x.Split('\t')).GroupBy(x=>x[0].Split(':')[1]);
        foreach(var g in groups){
            var changes=new List<string>();
            try{
              using(Transaction tx=db.TransactionManager.StartTransaction()){
                ObjectId id=db.GetObjectId(false,new Handle(Int64.Parse(g.Key,NumberStyles.HexNumber)),0);
                var t=(Table)tx.GetObject(id,OpenMode.ForWrite);
                var hs=new double[t.Rows.Count];var ws=new double[t.Columns.Count];
                for(int r=0;r<hs.Length;r++)hs[r]=t.Rows[r].Height;
                for(int c=0;c<ws.Length;c++)ws[c]=t.Columns[c].Width;
                var sizes=new Dictionary<string,double>();
                foreach(var f in g){
                  string[] key=f[0].Split(':');
                  int r=Int32.Parse(key[2])-1,c=Int32.Parse(key[3])-1;
                  Cell cell=t.Cells[r,c];
                  string expected=Dec(f[1]),translation=Dec(f[2]);
                  if (cell.TextString!=expected || Reason(cell)!="" || String.IsNullOrWhiteSpace(translation))
                    throw new InvalidOperationException("Cell changed or is not plain text.");
                  if (cell.IsFormatEditable!=false) sizes[f[0]]=cell.TextHeight??0;
                  cell.TextString=translation;
                  if(f.Length>3&&f[3]!=""){
                    var styles=(TextStyleTable)tx.GetObject(db.TextStyleTableId,OpenMode.ForRead);
                    if(styles.Has(f[3])&&cell.IsFormatEditable!=false)cell.TextStyleId=styles[f[3]];
                  }
                  changes.Add("OK\t"+f[0]);
                }
                // Rebuilding an existing table via GenerateLayout can destroy
                // formula contents. Recompute only its cached block. Let CAD
                // wrap first, then try small height steps on expanded rows.
                t.RecomputeTableBlock(true);
                foreach(double factor in new double[]{.95,.90,.85}){
                   var expanded=new HashSet<int>();
                   for(int r=0;r<hs.Length;r++)if(t.Rows[r].Height>hs[r]+1e-6)expanded.Add(r);
                   if(expanded.Count==0)break;
                   foreach(var item in sizes){
                     string[] key=item.Key.Split(':');
                     int r=Int32.Parse(key[2])-1,c=Int32.Parse(key[3])-1;
                     if(!expanded.Contains(r)||item.Value<=0)continue;
                     Cell cell=t.Cells[r,c];
                     double h=item.Value*factor;
                     if ((cell.TextHeight??0)>h)cell.TextHeight=h;
                   }
                   foreach(int r in expanded)t.Rows[r].Height=hs[r];
                   t.RecomputeTableBlock(true);
                }
                bool resized=false;
                for(int r=0;r<hs.Length;r++)if(Math.Abs(hs[r]-t.Rows[r].Height)>1e-6)resized=true;
                for(int c=0;c<ws.Length;c++)if(Math.Abs(ws[c]-t.Columns[c].Width)>1e-6)resized=true;
                if(resized)changes.Add("SIZE\t"+g.Key);
                foreach(var item in sizes){
                   string[] key=item.Key.Split(':');
                   int r=Int32.Parse(key[2])-1,c=Int32.Parse(key[3])-1;
                   Cell cell=t.Cells[r,c];
                   double height=cell.TextHeight??0;
                   if(Math.Abs(hs[r]-t.Rows[r].Height)>1e-6||Math.Abs(ws[c]-t.Columns[c].Width)>1e-6)
                      changes.Add("ROW\t"+item.Key+"\t"+Num(item.Value)+"\t"+Num(height));
                   if(height+1e-6<.85*item.Value)throw new InvalidOperationException("Height guard.");
                }
                tx.Commit();
              }
              log.AddRange(changes);
            }catch(System.Exception ex){
               foreach(var f in g)log.Add("FAIL\t"+f[0]+"\t"+Enc(ex.Message));
            }
        }
        log.Add("END");
        File.WriteAllLines(path+".done",log,new UTF8Encoding(false));
    }
 }
}
