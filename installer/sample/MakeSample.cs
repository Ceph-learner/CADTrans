// Synthetic training fixture, authored entirely from primitives on a new database.
// Build-time only. The installer embeds the DWG, never the Autodesk SDK or a template.
using System;
using System.IO;
using System.Text;
using Autodesk.AutoCAD.DatabaseServices;
using Autodesk.AutoCAD.Geometry;
using Autodesk.AutoCAD.Runtime;

public class MakeSample {
    static Database db;
    static Transaction tx;
    static BlockTableRecord space;
    static ObjectId style;
    static Point3d P(double x,double y){return new Point3d(x,y,0);}
    static void Add(Entity e,short color=7){
        e.ColorIndex=color;
        space.AppendEntity(e);tx.AddNewlyCreatedDBObject(e,true);
    }
    static void L(double x,double y,double u,double v,short color=7){
        Add(new Line(P(x,y),P(u,v)),color);
    }
    static void Box(double x,double y,double x1,double y1,short color=7,double angle=0){
        var p=new Polyline();
        p.AddVertexAt(0,new Point2d(x,y),0,0,0);
        p.AddVertexAt(1,new Point2d(x1,y),0,0,0);
        p.AddVertexAt(2,new Point2d(x1,y1),0,0,0);
        p.AddVertexAt(3,new Point2d(x,y1),0,0,0);
        p.Closed=true;
        if(angle!=0)p.TransformBy(Matrix3d.Rotation(angle,Vector3d.ZAxis,P((x+x1)/2,(y+y1)/2)));
        Add(p,color);
    }
    static void T(double x,double y,string s,double h=3.8,short color=7,double angle=0){
        var t=new DBText();
        t.SetDatabaseDefaults(db);t.TextStyleId=style;
        t.TextString=s;t.Height=h;t.Rotation=angle;
        t.HorizontalMode=TextHorizontalMode.TextCenter;t.VerticalMode=TextVerticalMode.TextVerticalMid;
        t.AlignmentPoint=P(x,y);
        Add(t,color);
        t.AdjustAlignment(db);
    }
    static void SampleTable(){
        var tb=new Table();
        tb.SetDatabaseDefaults(db);
        tb.TableStyle=db.Tablestyle;
        tb.SetSize(5,3);
        tb.SetRowHeight(21.0);
        tb.Columns[0].Width=20;tb.Columns[1].Width=73;tb.Columns[2].Width=29;
        tb.Position=P(262,220);
        string[,] content={{"设备表","",""},{"编号","设备名称","数量"},{"01","端子排","1"},{"02","控制开关","2"},{"03","信号灯","2"}};
        for(int r=0;r<5;r++)for(int c=0;c<3;c++){
            if(r==0&&c>0)continue;
            var cell=tb.Cells[r,c];
            cell.TextStyleId=style;
            cell.TextHeight=r==0?4.5:3.6;
            cell.TextString=content[r,c];
            cell.Alignment=CellAlignment.MiddleCenter;
        }
        tb.GenerateLayout();
        Add(tb);
    }
    static void Draw(){
        Box(5,5,395,265);
        Box(6,6,394,264,152);
        L(6,231,394,231,152);
        L(82,231,82,264,152);
        L(313,231,313,264,152);
        T(44,248,"CADTRANS",6.3,152);
        T(197.5,248,"端子排接线练习图",6.3);
        // This inclined stamp is a normal editable entity. The same
        // conservative angle checks apply here as for any drawing.
        double stampAngle=Math.PI/12;
        Box(321.5,242,385.5,253,152,stampAngle);
        T(353.5,247.5,"练习专用",4,152,stampAngle);
        Box(16,59,252,220);
        double[] cols={16,90,128,210,252};
        for(int i=1;i<4;i++)L(cols[i],59,cols[i],220);
        L(16,202,252,202,152);
        string[] hd={"信号名称","端子号","接线示意","设备代号"};
        for(int i=0;i<4;i++)T((cols[i]+cols[i+1])/2,211,hd[i],3.6,152);
        string[] names={"断路器跳闸回路(2)","保护动作","交流电源","位置反馈","备用"};
        string[] tags={"-QF1","-KA1","-XT2","-S1","---"};
        for(int i=0;i<5;i++){
            double y=202-(i+.5)*28.6;
            if(i!=0)L(16,y+14.3,252,y+14.3);
            T(53,y,names[i],4.1);
            T(109,y,"XT1:0"+(i+1),3.8);
            Add(new Circle(P(140,y),Vector3d.ZAxis,2.2),152);
            Add(new Circle(P(198,y),Vector3d.ZAxis,2.2),152);
            if(i<4){
                L(142.2,y,195.8,y);
                T(169,y+5.3,"W0"+(i+1),2.7,152);
            }else{
                for(int seg=0;seg<9;seg++)L(145+5.5*seg,y,148+5.5*seg,y,152);
            }
            T(231,y,tags[i],4);
        }
        SampleTable();
        Box(262,59,384,105,152);
        L(283,59,283,105,152);
        T(272.5,82,"校对练习",3.5,152,Math.PI/2);
        T(333.5,91,"XT1:01   /   -QF1",4.3);
        T(333.5,73,"XT1:02   /   -KA1",4.3);
        Box(16,17,384,48);
        L(124,17,124,48);
        L(178,17,178,48);
        L(298,17,298,48);
        L(352,17,352,48);
        T(70,32.5,"电气二次",4.6,152);
        T(151,32.5,"图号",3.6);
        T(238,32.5,"CT-EX-001",5.2);
        T(325,32.5,"版本",3.6);
        T(368,32.5,"A",4.2);
    }
    [CommandMethod("CADTRANS_MAKE_SAMPLE")]
    public static void Build(){
        string dir=Environment.GetEnvironmentVariable("CADTRANS_SAMPLE_DIR");
        var prev=HostApplicationServices.WorkingDatabase;
        try{
            using(db=new Database(true,true)){
                HostApplicationServices.WorkingDatabase=db;
                db.Insunits=UnitsValue.Millimeters;
                using(tx=db.TransactionManager.StartTransaction()){
                    var bt=(BlockTable)tx.GetObject(db.BlockTableId,OpenMode.ForRead);
                    space=(BlockTableRecord)tx.GetObject(bt[BlockTableRecord.ModelSpace],OpenMode.ForWrite);
                    var styles=(TextStyleTable)tx.GetObject(db.TextStyleTableId,OpenMode.ForWrite);
                    var ts=new TextStyleTableRecord();
                    ts.Name="CT_DEMO";ts.FileName="simsun.ttc";
                    style=styles.Add(ts);tx.AddNewlyCreatedDBObject(ts,true);
                    Draw();
                    var vt=(ViewportTable)tx.GetObject(db.ViewportTableId,OpenMode.ForRead);
                    foreach(ObjectId id in vt){
                        var v=(ViewportTableRecord)tx.GetObject(id,OpenMode.ForWrite);
                        if(v.Name.Equals("*Active",StringComparison.OrdinalIgnoreCase)){
                            v.CenterPoint=new Point2d(200,135);
                            v.Height=295;v.Width=450;
                        }
                    }
                    tx.Commit();
                }
                var info=new DatabaseSummaryInfoBuilder();
                info.Author="CADTrans";info.Title="CADTrans training example";
                info.Subject="Editable drawing practice. No project data.";
                db.SummaryInfo=info.ToDatabaseSummaryInfo();
                db.UpdateExt(true);
                db.SaveAs(Path.Combine(dir,"practice.dwg"),DwgVersion.AC1027);
            }
        }catch(System.Exception ex){
            File.WriteAllText(Path.Combine(dir,"sample-error.log"),ex.ToString());
        }finally{
            HostApplicationServices.WorkingDatabase=prev;
        }
    }
}
