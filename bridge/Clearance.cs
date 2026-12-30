// Optional, read-only final proof for open labels. Core Console's ssget _C
// depends on the viewport. Work in database coordinates from the edited copy.
// Never use this pass to remove an identified overflow or change any entity.
using System;
using System.Collections.Generic;
using System.Globalization;
using Autodesk.AutoCAD.ApplicationServices.Core;
using Autodesk.AutoCAD.DatabaseServices;
using Autodesk.AutoCAD.Geometry;
using Autodesk.AutoCAD.Runtime;

[assembly: CommandClass(typeof(CADTrans.Clearance))]

namespace CADTrans {
 public sealed class Clearance {
    struct Box {
        public ObjectId Id;
        public Link Child;
        public bool SolidBlock;
        public sbyte Slope;
        public double L, R, B, T;
        public Box(ObjectId id, Point3d a, Point3d b) {
            Id = id; Slope=0; Child=null; SolidBlock=false; L = Math.Min(a.X, b.X); R = Math.Max(a.X, b.X);
            B = Math.Min(a.Y, b.Y); T = Math.Max(a.Y, b.Y);
            if (!(L > -1e90 && R < 1e90 && B > -1e90 && T < 1e90))
                throw new InvalidOperationException("Unreliable bounds");
        }
        public void Include(Box other) {
            L = Math.Min(L, other.L); R = Math.Max(R, other.R);
            B = Math.Min(B, other.B); T = Math.Max(T, other.T);
        }
        public static Box Straight(ObjectId id, Point3d a, Point3d b) {
            var box=new Box(id,a,b);
            if (a.X!=b.X && a.Y!=b.Y)
                box.Slope=(sbyte)((a.X<b.X)==(a.Y<b.Y)?1:-1);
            return box;
        }
        // The broad phase has checked both Cartesian projections. For a thin
        // straight segment one more separating axis is sufficient: its normal.
        // Keep contact at a corner and very small numerical gaps as hits.
        public bool MayCross(Box b) {
            if (Slope==0) return true;
            double dx=R-L, dy=Slope*(T-B), y0=Slope>0?B:T;
            double a=(b.L-L)*dy, c=(b.R-L)*dy;
            double scale=Math.Max(Math.Max(Math.Abs(L),Math.Abs(R)),
                                  Math.Max(Math.Abs(B),Math.Abs(T)));
            double fuzz=(1+dx+Math.Abs(dy))*Math.Max(1e-7,scale*1e-13);
            return (b.B-y0)*dx<=Math.Max(a,c)+fuzz && (b.T-y0)*dx>=Math.Min(a,c)-fuzz;
        }
        public bool Touches(Box b) {return L <= b.R && R >= b.L && B <= b.T && T >= b.B;}
        public bool Inside(Box b) {return L > b.L && R < b.R && B > b.B && T < b.T;}
        public void Grow(double pad) { L -= pad; R += pad; B -= pad; T += pad; }
    }

    // A shared hierarchy of enclosing rectangles per layout. Objects are read
    // once, including later translations. We do not scan every entity per note.
    sealed class Tree {
        static readonly IComparer<Box> ByX = Comparer<Box>.Create(
            (a,b) => (a.L+a.R).CompareTo(b.L+b.R));
        static readonly IComparer<Box> ByY = Comparer<Box>.Create(
            (a,b) => (a.B+a.T).CompareTo(b.B+b.T));
        readonly Box bounds;
        readonly Tree left, right;
        readonly int start, end;
        public Tree(Box[] items, int first, int count) {
            start = first; end = first+count;
            Box b = items[start];
            for (int i=start+1; i<end; i++) b.Include(items[i]);
            bounds = b;
            if (count <= 16) return;
            Array.Sort(items, start, count, b.R-b.L >= b.T-b.B ? ByX : ByY);
            int k = count/2;
            left = new Tree(items, start, k);
            right = new Tree(items, start+k, count-k);
        }
        public bool Hit(Box[] items, Box note, Scene scene, Probe q, int depth) {
            if (!bounds.Touches(note)) return false;
            if (left != null) return left.Hit(items,note,scene,q,depth) || right.Hit(items,note,scene,q,depth);
            for (int i=start; i<end; i++) {
                Box item=items[i];
                if (item.Id==note.Id || !item.Touches(note) || !item.MayCross(note)) continue;
                if (item.Child!=null) {
                    if (scene.HitBlock(item.Child,note,q,depth)) return true;
                } else { q.WholeBlock=item.SolidBlock; return true; }
            }
            return false;
        }
    }

    static Box Extent(Entity e) {
        Extents3d ext = e.GeometricExtents;
        return new Box(e.ObjectId, ext.MinPoint, ext.MaxPoint);
    }

    static bool TextBox(Entity e, out Box box) {
        box = Extent(e);
        DBText text = e as DBText;
        MText mt = e as MText;
        if (text == null && mt == null) return false;
        double h = mt != null ? mt.TextHeight : text.Height;
        if (!(h > 1e-6 && box.R > box.L && box.T > box.B)) return false;
        Point3d anchor = mt != null ? mt.Location :
            (text.IsDefaultAlignment ? text.Position : text.AlignmentPoint);
        box.Include(new Box(e.ObjectId,anchor,anchor));
        // Keep a gap on all sides even if adjacent CAD objects only touch.
        // Expanding the real bounds is deliberately more conservative than
        // looking for another text insertion point or checking just the width.
        box.Grow(0.30*h);
        return true;
    }

    static void AddGeometry(Entity e, List<Box> items, ref Box? cover, Transaction tx) {
        if (e == null) throw new InvalidOperationException("Unknown entity");
        Viewport viewport = e as Viewport;
        if (viewport != null && viewport.Number == 1) return; // overall paper space
        if (e.Layer.Equals("CADTR_ORIGINAL", StringComparison.OrdinalIgnoreCase) &&
            ((LayerTableRecord)tx.GetObject(e.LayerId,OpenMode.ForRead)).IsOff) return;
        // An empty note has no extents in some AutoCAD releases.
        DBText dbt = e as DBText;
        if (dbt != null && String.IsNullOrEmpty(dbt.TextString)) return;
        if (e is Ray || e is Xline || e is ProxyEntity)
            throw new InvalidOperationException("Unknown extent");
        Box b = Extent(e);
        Polyline pl = e as Polyline;
        if (e is Line || pl != null) {
            Box c = cover ?? b; c.Include(b); cover = c;
        }
        Line line = e as Line;
        if (line != null && line.Thickness==0.0) {
            items.Add(Box.Straight(e.ObjectId,line.StartPoint,line.EndPoint));
            return;
        }
        // A closed frame is not a filled obstacle. Split only straight, thin,
        // zero-thickness segments. Curves and solids retain their outer box.
        if (pl != null && pl.NumberOfVertices > 1 && !pl.HasBulges &&
            !pl.HasWidth && pl.Thickness == 0.0) {
            Point3d first = pl.GetPoint3dAt(0), prior = first;
            for (int i=1; i<pl.NumberOfVertices; i++) {
                Point3d pt = pl.GetPoint3dAt(i);
                items.Add(Box.Straight(e.ObjectId,prior,pt)); prior = pt;
            }
            if (pl.Closed) items.Add(Box.Straight(e.ObjectId,prior,first));
            return;
        }
        BlockReference br = e as BlockReference;
        if (br != null && !(br is Table)) {
            b.SolidBlock=true;
            try {
                if (br.GetType()==typeof(BlockReference) && !br.IsDynamicBlock &&
                    br.Annotative!=AnnotativeStates.True && br.Normal.X==0.0 && br.Normal.Y==0.0)
                    b.Child=new Link(br);
            } catch (System.Exception) { b.Child=null; }
            // Edited attributes can project beyond the reference's extents.
            foreach (ObjectId id in br.AttributeCollection) {
                var attr = (AttributeReference)tx.GetObject(id,OpenMode.ForRead);
                if (!attr.Invisible && !String.IsNullOrEmpty(attr.TextString)) items.Add(Extent(attr));
            }
        }
        items.Add(b);
    }

    // Only simple static INSERTs get a narrower test. A block's matrix maps
    // definition coordinates to its owner's coordinate system. Transform the
    // *entire* padded label back, taking the envelope of all four corners. No
    // block is exploded, refreshed, written, or resolved from an external file.
    sealed class Link {
        public readonly ObjectId Record;
        readonly Matrix3d inverse;
        public Link(BlockReference br) {
            Record = br.BlockTableRecord;
            inverse = br.BlockTransform.Inverse();
        }
        public Box Local(Box note) {
            ObjectId id = note.Id;
            Box r = new Box(id, new Point3d(note.L,note.B,0).TransformBy(inverse),
                               new Point3d(note.R,note.T,0).TransformBy(inverse));
            r.Include(new Box(id, new Point3d(note.L,note.T,0).TransformBy(inverse),
                                  new Point3d(note.R,note.B,0).TransformBy(inverse)));
            return r;
        }
    }

    sealed class Probe {
        public bool Covered;
        public bool Unknown;
        public bool WholeBlock;
        public int Visited;
    }

    sealed class Geometry {
        public readonly Box? Cover;
        public readonly Box[] Items;
        public readonly Tree Root;
        public Geometry(Box? cover,List<Box> items) {
            Cover = cover;
            Items = items.ToArray();
            Root = new Tree(Items,0,Items.Length);
        }
        public bool Hit(Box note, Scene scene, Probe q, int depth) {
            if (Cover.HasValue && note.Inside(Cover.Value)) q.Covered=true;
            return Root.Hit(Items,note,scene,q,depth);
        }
    }

    sealed class Stats {
        public int Clear, Collision, Uncertain, Edge, SolidBlock, Opened;
        public void Print(int total) {
            try {
                Application.DocumentManager.MdiActiveDocument.Editor.WriteMessage(
                    "\n>>>CADTR-CHECK TOTAL={0} CLEAR={1} HIT={2} UNKNOWN={3} EDGE={4} BLOCK={5} OPENED={6}<<<\n",
                    total,Clear,Collision,Uncertain,Edge,SolidBlock,Opened);
            } catch (System.Exception) { }
        }
    }

    sealed class Scene {
        readonly Transaction tx;
        readonly Stats stats;
        readonly Dictionary<ObjectId,Geometry> definitions = new Dictionary<ObjectId,Geometry>();
        public Scene(Transaction tx, Stats stats) { this.tx=tx; this.stats=stats; }

        Geometry Read(BlockTableRecord record, Dictionary<ObjectId,int> requested, List<Box> checks) {
            Box? cover = null;
            var items = new List<Box>();
            foreach (ObjectId id in record) {
                Entity e = tx.GetObject(id,OpenMode.ForRead) as Entity;
                AddGeometry(e,items,ref cover,tx);
                Box note;
                if (requested != null && requested.ContainsKey(id) && TextBox(e,out note))
                    checks.Add(note);
            }
            return items.Count>0 ? new Geometry(cover,items) : null;
        }

        Geometry GetDefinition(ObjectId id) {
            Geometry value;
            if (definitions.TryGetValue(id,out value)) return value;
            try {
                var r = (BlockTableRecord)tx.GetObject(id,OpenMode.ForRead);
                if (!r.IsLayout && !r.IsAnonymous && !r.IsFromExternalReference &&
                    !r.IsFromOverlayReference && !r.IsDynamicBlock && !r.IsDependent)
                    value=Read(r,null,null);
                if (value != null) stats.Opened++;
            } catch (System.Exception) { value=null; }
            // Remember a failed lookup too. Repeated placements must not
            // repeatedly inspect an unusable definition.
            definitions[id]=value;
            return value;
        }

        public bool HitBlock(Link link, Box note, Probe q, int depth) {
            if (depth>=8 || ++q.Visited>256) { q.Unknown=true; return true; }
            try {
                Geometry g=GetDefinition(link.Record);
                if (g==null) { q.WholeBlock=true; return true; }
                return g.Hit(link.Local(note),this,q,depth+1);
            } catch (System.Exception) { q.Unknown=true; return true; }
        }

        public void CheckSpace(ObjectId owner, Dictionary<ObjectId,int> requested, char[] result) {
            var record = (BlockTableRecord)tx.GetObject(owner,OpenMode.ForRead);
            if (!record.IsLayout) { stats.Uncertain+=requested.Count; return; }
            var checks = new List<Box>();
            var geometry = Read(record,requested,checks);
            if (geometry==null) { stats.Uncertain+=requested.Count; return; }
            stats.Uncertain+=requested.Count-checks.Count;
            foreach (Box note in checks) {
                var q = new Probe();
                if (geometry.Hit(note,this,q,0)) {
                    if (q.Unknown) stats.Uncertain++;
                    else if (q.WholeBlock) stats.SolidBlock++;
                    else stats.Collision++;
                } else if (!q.Covered) stats.Edge++;
                else { result[requested[note.Id]] = '1'; stats.Clear++; }
            }
        }
    }

    // Input is a list of handles. The reply is a positional, versioned bit
    // string. No job paths, drawing text or account data cross this boundary.
    [LispFunction("CADTRCLEARANCE")]
    public static string Query(ResultBuffer args) {
        if (args == null) return "";
        try {
            var db = Application.DocumentManager.MdiActiveDocument.Database;
            var requests = new Dictionary<ObjectId, Dictionary<ObjectId,int>>();
            using (var tx = db.TransactionManager.StartOpenCloseTransaction()) {
                int n = 0;
                foreach (TypedValue tv in args) {
                    if (tv.TypeCode == (int)LispDataType.ListBegin ||
                        tv.TypeCode == (int)LispDataType.ListEnd) continue;
                    if (tv.TypeCode != (int)LispDataType.Text) return "";
                    long h = Int64.Parse((string)tv.Value,NumberStyles.HexNumber,CultureInfo.InvariantCulture);
                    ObjectId id = db.GetObjectId(false,new Handle(h),0);
                    ObjectId owner = tx.GetObject(id,OpenMode.ForRead).OwnerId;
                    Dictionary<ObjectId,int> set;
                    if (!requests.TryGetValue(owner,out set))
                        requests[owner] = set = new Dictionary<ObjectId,int>();
                    set.Add(id,n++);
                }
                char[] result = new string('0',n).ToCharArray();
                var stats=new Stats();
                var scene=new Scene(tx,stats);
                foreach (var pair in requests) {
                    try { scene.CheckSpace(pair.Key,pair.Value,result); }
                    catch (System.Exception) {
                        // A single missing extent prevents proving this whole
                        // space is clear. Other layouts may still be usable.
                        stats.Uncertain+=pair.Value.Count;
                        foreach (int index in pair.Value.Values) result[index]='0';
                    }
                }
                tx.Commit();
                stats.Print(n);
                return "C1:" + new string(result);
            }
        } catch (System.Exception) { return ""; }
    }
 }
}
